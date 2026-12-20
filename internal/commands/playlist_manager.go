package commands

import (
	"fmt"
	"encoding/json"
	"os"
	"time"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/dispatcher/handlers/filters"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
)

var playlistSelection = struct {
	sync.Mutex
	entries map[int64][]m3uEntry
	category map[int64]string
	awaiting map[int64]bool
	selected map[int64][]string
}{entries: make(map[int64][]m3uEntry), category: make(map[int64]string), awaiting: make(map[int64]bool), selected: make(map[int64][]string)}

func (m *command) LoadPlaylistManager(d dispatcher.Dispatcher) {
	d.AddHandler(handlers.NewMessage(filters.Message.Text, playlistSelectionInput))
}

func playlistCategoryName(category string) string {
	switch category {
	case "short_drama": return "Short Drama"
	case "series_short_drama": return "Series short drama"
	case "vod": return "VOD"
	case "music": return "Music"
	}
	return category
}

func getPlaylistCategory(category string) ([]m3uEntry, error) {
	base := strings.TrimRight(os.Getenv("M3U_ADMIN_URL"), "/")
	secret := os.Getenv("M3U_ADMIN_SECRET")
	if base == "" || secret == "" { return nil, fmt.Errorf("M3U admin URL and secret must be configured in Railway") }
	req, err := http.NewRequest(http.MethodGet, base+"?category="+url.QueryEscape(category), nil)
	if err != nil { return nil, err }
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := (&http.Client{Timeout:20*time.Second}).Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { return nil, fmt.Errorf("M3U admin API returned HTTP %d", resp.StatusCode) }
	var result m3uResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil { return nil, err }
	return result.Entries, nil
}

func playlistCategoryButtons(action string) *tg.ReplyInlineMarkup {
	return adminMarkup(
		[]tg.KeyboardButtonClass{adminButton("🎬 Short Drama", action+"_short_drama")},
		[]tg.KeyboardButtonClass{adminButton("📺 Series short drama", action+"_series_short_drama")},
		[]tg.KeyboardButtonClass{adminButton("📽 VOD", action+"_vod")},
		[]tg.KeyboardButtonClass{adminButton("🎵 Music", action+"_music")},
		[]tg.KeyboardButtonClass{adminButton("⬅️ Back", "home")},
	)
}

func renderPlaylistEntries(entries []m3uEntry, category, mode string) (string, *tg.ReplyInlineMarkup) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %d videos\n\n", playlistCategoryName(category), len(entries))
	if len(entries) == 0 { b.WriteString("This playlist is empty.") } else {
		for i, entry := range entries {
			title := strings.TrimSpace(entry.Title)
			if title == "" { title = entry.ID }
			fmt.Fprintf(&b, "%d. %s\n", i+1, title)
		}
	}
	if mode == "clean" {
		b.WriteString("\nTap a video's Delete button, use Delete Selected for numbered selection, or Clean All to empty this playlist.")
		rows := make([][]tg.KeyboardButtonClass, 0, len(entries)+4)
		for i, entry := range entries {
			title := strings.TrimSpace(entry.Title)
			if title == "" { title = entry.ID }
			if len(title) > 28 { title = title[:28] }
			rows = append(rows, []tg.KeyboardButtonClass{adminButton(fmt.Sprintf("🗑 Delete %d · %s", i+1, title), "playlist_del_"+category+"_"+entry.ID)})
		}
		if len(entries) > 0 {
			rows = append(rows, []tg.KeyboardButtonClass{adminButton("🧹 Clean All", "clean_all_"+category)})
			rows = append(rows, []tg.KeyboardButtonClass{adminButton("🗑 Delete Selected", "clean_delete_"+category)})
		}
		rows = append(rows, []tg.KeyboardButtonClass{adminButton("⬅️ Back", "playlists")})
		return b.String(), adminMarkup(rows...)
	}
	return b.String(), adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Back", "playlists")})
}

func playlistSelectionInput(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return nil }
	if u.EffectiveMessage == nil || u.EffectiveMessage.Message == nil { return nil }
	chatID := u.EffectiveChat().GetID()
	playlistSelection.Lock()
	entries, pending := playlistSelection.entries[chatID]
	category := playlistSelection.category[chatID]
	awaiting := playlistSelection.awaiting[chatID]
	playlistSelection.Unlock()
	if !pending || !awaiting { return nil }
	raw := strings.TrimSpace(u.EffectiveMessage.Message.Message)
	if raw == "" || strings.HasPrefix(raw, "/") { return nil }
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '-' || r == ',' || r == ' ' || r == '\n' || r == '\t' })
	indices := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > len(entries) {
			_, _ = ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Invalid number %q. Send video numbers like 1-2-8-10. Valid range: 1-%d.", part, len(entries))), nil)
			return dispatcher.EndGroups
		}
		if !seen[n] { indices = append(indices, n); seen[n] = true }
	}
	if len(indices) == 0 {
		_, _ = ctx.Reply(u, ext.ReplyTextString("Send one or more video numbers, for example: 1-2-8-10."), nil)
		return dispatcher.EndGroups
	}
	selectedIDs := make([]string, 0, len(indices))
	for _, n := range indices { selectedIDs = append(selectedIDs, entries[n-1].ID) }
	playlistSelection.Lock()
	playlistSelection.selected[chatID] = selectedIDs
	playlistSelection.awaiting[chatID] = false
	playlistSelection.Unlock()
	_, _ = ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("⚠️ Confirm deleting %d item(s) from %s?", len(selectedIDs), playlistCategoryName(category))), &ext.ReplyOpts{Markup: adminMarkup(
		[]tg.KeyboardButtonClass{adminButton("✅ Confirm delete", "clean_confirm"), adminButton("❌ Cancel", "clean_cancel")},
	)})
	return dispatcher.EndGroups
}
