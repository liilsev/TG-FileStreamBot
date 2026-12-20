package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/dispatcher/handlers/filters"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
)

const managementAdminID int64 = 6249293492

type catalogVideo struct {
	ID string `json:"id"`
	Title string `json:"title"`
}
type catalogResponse struct {
	TotalVideos int `json:"total_videos"`
	Videos []catalogVideo `json:"videos"`
}
type m3uEntry struct {
	ID string `json:"id"`
	Title string `json:"title"`
	StreamURL string `json:"stream_url"`
	Category string `json:"category"`
}
type m3uResponse struct {
	Entries []m3uEntry `json:"entries"`
}

var confirmations = struct {
	sync.Mutex
	items map[string]time.Time
}{items: make(map[string]time.Time)}

func (m *command) LoadManage(d dispatcher.Dispatcher) {
	d.AddHandler(handlers.NewCommand("manage", managePanel))
	d.AddHandler(handlers.NewMessage(filters.Message.Text, manageQuickButton))
	d.AddHandler(handlers.NewCallbackQuery(filters.CallbackQuery.Prefix("adm_"), manageCallback))
	d.AddHandler(handlers.NewCommand("catalog", manageCatalog))
	d.AddHandler(handlers.NewCommand("catalogdelete", manageCatalogDelete))
	d.AddHandler(handlers.NewCommand("catalogconfirm", manageCatalogConfirm))
		d.AddHandler(handlers.NewCommand("m3u", manageM3U))
	d.AddHandler(handlers.NewCommand("m3udelete", manageM3UDelete))
	d.AddHandler(handlers.NewCommand("m3uconfirm", manageM3UConfirm))
		m.log.Named("manage").Info("Loaded admin management commands")
}

func isManagementAdmin(u *ext.Update) bool {
	return u != nil && u.EffectiveUser() != nil && u.EffectiveUser().ID == managementAdminID &&
		u.EffectiveChat() != nil && u.EffectiveChat().GetID() == managementAdminID
}

func managementReply(ctx *ext.Context, u *ext.Update, message string) error {
	if !isManagementAdmin(u) {
		return dispatcher.EndGroups
	}
	ctx.Reply(u, ext.ReplyTextString(message), nil)
	return nil
}

func adminMarkup(rows ...[]tg.KeyboardButtonClass) *tg.ReplyInlineMarkup {
	markup := &tg.ReplyInlineMarkup{}
	for _, buttons := range rows { markup.Rows = append(markup.Rows, tg.KeyboardButtonRow{Buttons: buttons}) }
	return markup
}
func adminButton(label, data string) tg.KeyboardButtonClass {
	return &tg.KeyboardButtonCallback{Text: label, Data: []byte("adm_" + data)}
}
func sendAdmin(ctx *ext.Context, chatID int64, text string, markup *tg.ReplyInlineMarkup) error {
	_, err := ctx.SendMessage(chatID, &tg.MessagesSendMessageRequest{Message:text, ReplyMarkup:markup})
	return err
}
func manageQuickButton(ctx *ext.Context, u *ext.Update) error {
	if u == nil || u.EffectiveMessage == nil || u.EffectiveMessage.Message == nil { return nil }
	if strings.TrimSpace(u.EffectiveMessage.Message.Message) != "Manage All Playlists" { return nil }
	return managePanel(ctx, u)
}
func managePanel(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	_, err := ctx.Reply(u, ext.ReplyTextString("🛠 FileStreamBot Management\nChoose what you want to manage:"), &ext.ReplyOpts{Markup:adminMarkup(
		[]tg.KeyboardButtonClass{adminButton("📂 Playlists", "playlists")},
		[]tg.KeyboardButtonClass{adminButton("📚 Catalog", "catalog")},
	)})
	return err
}
func manageCallback(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	q := u.CallbackQuery
	if q == nil { return nil }
	_, _ = ctx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{QueryID:q.QueryID})
	chatID := u.EffectiveChat().GetID()
	data := strings.TrimPrefix(string(q.Data), "adm_")
	switch {
	case data == "playlists":
		return sendAdmin(ctx, chatID, "📂 M3U Playlist\nChoose a playlist to manage:", playlistCategoryButtons("view_cat"))
	case strings.HasPrefix(data, "view_cat_"):
		category := strings.TrimPrefix(data, "view_cat_")
		if category != "short_drama" && category != "series_short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		playlistSelection.Lock()
		playlistSelection.entries[chatID] = entries
		playlistSelection.category[chatID] = category
		playlistSelection.awaiting[chatID] = false
		delete(playlistSelection.selected, chatID)
		playlistSelection.Unlock()
		body, markup := renderPlaylistEntries(entries, category, "clean")
		return sendAdmin(ctx, chatID, body, markup)
	case data == "clean_menu":
		playlistSelection.Lock()
		delete(playlistSelection.entries, chatID)
		delete(playlistSelection.category, chatID)
		delete(playlistSelection.awaiting, chatID)
		delete(playlistSelection.selected, chatID)
		playlistSelection.Unlock()
		return sendAdmin(ctx, chatID, "📂 Choose a playlist:", playlistCategoryButtons("view_cat"))
	case strings.HasPrefix(data, "clean_cat_"):
		category := strings.TrimPrefix(data, "clean_cat_")
		if category != "short_drama" && category != "series_short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		playlistSelection.Lock()
		playlistSelection.entries[chatID] = entries
		playlistSelection.category[chatID] = category
		playlistSelection.awaiting[chatID] = false
		delete(playlistSelection.selected, chatID)
		playlistSelection.Unlock()
		body, markup := renderPlaylistEntries(entries, category, "clean")
		return sendAdmin(ctx, chatID, body, markup)
	case strings.HasPrefix(data, "clean_all_") && !strings.HasPrefix(data, "clean_all_confirm_"):
		category := strings.TrimPrefix(data, "clean_all_")
		if category != "short_drama" && category != "series_short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		if len(entries) == 0 { return sendAdmin(ctx, chatID, "This playlist is already empty.", adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Back", "playlists")})) }
		rememberConfirmation("playlist-clean-all:"+category)
		return sendAdmin(ctx, chatID, fmt.Sprintf("⚠️ Clean all %d videos from %s? Telegram files will not be deleted.", len(entries), playlistCategoryName(category)), adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("✅ Confirm Clean All", "clean_all_confirm_"+category)},
			[]tg.KeyboardButtonClass{adminButton("❌ Cancel", "view_cat_"+category)},
		))
	case strings.HasPrefix(data, "clean_all_confirm_"):
		category := strings.TrimPrefix(data, "clean_all_confirm_")
		if category != "short_drama" && category != "series_short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		if !consumeConfirmation("playlist-clean-all:"+category) { return sendAdmin(ctx, chatID, "Confirmation expired. Open the playlist again.", playlistCategoryButtons("view_cat")) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		deleted := 0
		for _, entry := range entries {
			if err := m3uRequest(http.MethodPost, "delete", entry.ID, nil); err != nil {
				updated, _ := getPlaylistCategory(category)
				body, markup := renderPlaylistEntries(updated, category, "clean")
				return sendAdmin(ctx, chatID, fmt.Sprintf("❌ Clean All stopped after %d of %d entries: %v\\n\\n%s", deleted, len(entries), err, body), markup)
			}
			deleted++
		}
		updated, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, fmt.Sprintf("✅ Removed %d entries. Refresh failed: %v", deleted, err), playlistCategoryButtons("view_cat")) }
		body, markup := renderPlaylistEntries(updated, category, "clean")
		return sendAdmin(ctx, chatID, fmt.Sprintf("✅ Cleaned %d entries from %s. Telegram files were untouched.\\n\\n%s", deleted, playlistCategoryName(category), body), markup)
	case strings.HasPrefix(data, "playlist_del_") && !strings.HasPrefix(data, "playlist_del_confirm_"):
		payload := strings.TrimPrefix(data, "playlist_del_")
		category := ""
		for _, candidate := range []string{"short_drama", "series_short_drama", "vod", "music"} {
			prefix := candidate + "_"
			if strings.HasPrefix(payload, prefix) { category = candidate; payload = strings.TrimPrefix(payload, prefix); break }
		}
		if category == "" || payload == "" { return sendAdmin(ctx, chatID, "Invalid video selection.", nil) }
		rememberConfirmation("playlist-video-delete:"+category+":"+payload)
		return sendAdmin(ctx, chatID, "⚠️ Delete this video entry from "+playlistCategoryName(category)+"? The Telegram file will remain untouched.", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("✅ Confirm delete", "playlist_del_confirm_"+category+"_"+payload)},
			[]tg.KeyboardButtonClass{adminButton("❌ Cancel", "view_cat_"+category)},
		))
	case strings.HasPrefix(data, "playlist_del_confirm_"):
		payload := strings.TrimPrefix(data, "playlist_del_confirm_")
		category := ""
		for _, candidate := range []string{"short_drama", "series_short_drama", "vod", "music"} {
			prefix := candidate + "_"
			if strings.HasPrefix(payload, prefix) { category = candidate; payload = strings.TrimPrefix(payload, prefix); break }
		}
		if category == "" || payload == "" || !consumeConfirmation("playlist-video-delete:"+category+":"+payload) {
			return sendAdmin(ctx, chatID, "Confirmation expired. Open the playlist again.", playlistCategoryButtons("view_cat"))
		}
		if err := m3uRequest(http.MethodPost, "delete", payload, nil); err != nil { return sendAdmin(ctx, chatID, "❌ Delete failed: "+err.Error(), nil) }
		updated, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "✅ Entry deleted, but playlist refresh failed: "+err.Error(), playlistCategoryButtons("view_cat")) }
		body, markup := renderPlaylistEntries(updated, category, "clean")
		return sendAdmin(ctx, chatID, "✅ Video entry deleted. Telegram file untouched.\\n\\n"+body, markup)
	case strings.HasPrefix(data, "clean_delete_"):
		category := strings.TrimPrefix(data, "clean_delete_")
		playlistSelection.Lock()
		entries, ok := playlistSelection.entries[chatID]
		current := playlistSelection.category[chatID]
		if ok && current == category { playlistSelection.awaiting[chatID] = true; delete(playlistSelection.selected, chatID) }
		playlistSelection.Unlock()
		if !ok || current != category || len(entries) == 0 { return sendAdmin(ctx, chatID, "Playlist is empty or expired. Open M3U Playlist again.", adminMarkup([]tg.KeyboardButtonClass{adminButton("Back","playlists")})) }
		return sendAdmin(ctx, chatID, fmt.Sprintf("✍️ Send the content numbers to delete from %s.\\n\\nExample: 1-2-8-10\\n\\nNothing is deleted until you press Confirm.", playlistCategoryName(category)), adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Back","playlists")}))
	case data == "clean_cancel":
		playlistSelection.Lock()
		delete(playlistSelection.selected, chatID)
		playlistSelection.awaiting[chatID] = false
		entries := playlistSelection.entries[chatID]
		category := playlistSelection.category[chatID]
		playlistSelection.Unlock()
		body, markup := renderPlaylistEntries(entries, category, "clean")
		return sendAdmin(ctx, chatID, "❎ Deletion cancelled.\\n\\n"+body, markup)
	case data == "clean_confirm":
		playlistSelection.Lock()
		ids := append([]string(nil), playlistSelection.selected[chatID]...)
		category := playlistSelection.category[chatID]
		playlistSelection.Unlock()
		if len(ids) == 0 { return sendAdmin(ctx, chatID, "No pending selection. Choose the playlist again.", playlistCategoryButtons("view_cat")) }
		for i, id := range ids {
			if err := m3uRequest(http.MethodPost, "delete", id, nil); err != nil {
				playlistSelection.Lock()
				delete(playlistSelection.selected, chatID)
				delete(playlistSelection.entries, chatID)
				delete(playlistSelection.category, chatID)
				delete(playlistSelection.awaiting, chatID)
				playlistSelection.Unlock()
				return sendAdmin(ctx, chatID, fmt.Sprintf("❌ Delete stopped after %d of %d items: %v\\nReopen M3U Playlist to refresh the list.", i, len(ids), err), playlistCategoryButtons("view_cat"))
			}
		}
		updated, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "✅ Deleted selected items, but could not refresh the playlist: "+err.Error(), playlistCategoryButtons("view_cat")) }
		playlistSelection.Lock()
		playlistSelection.entries[chatID] = updated
		delete(playlistSelection.selected, chatID)
		playlistSelection.awaiting[chatID] = false
		playlistSelection.Unlock()
		body, markup := renderPlaylistEntries(updated, category, "clean")
		return sendAdmin(ctx, chatID, fmt.Sprintf("✅ Deleted %d item(s).\\n\\n", len(ids))+body, markup)
	case data == "home":
		return sendAdmin(ctx, chatID, "🛠 FileStreamBot Management\nChoose what you want to manage:", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("📂 Playlists", "playlists")},
			[]tg.KeyboardButtonClass{adminButton("📚 Catalog", "catalog")}))
	case data == "m3u":
		var result m3uResponse
		if err:=m3uRequest(http.MethodGet,"","",&result); err!=nil { return sendAdmin(ctx,chatID,"M3U API error: "+err.Error(),adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Back","home")})) }
		rows:=[][]tg.KeyboardButtonClass{}
		var details strings.Builder
		fmt.Fprintf(&details, "📺 Saved M3U links · %d entries\n\n", len(result.Entries))
		const pageSize = 10
		for i, e := range result.Entries {
			title := strings.TrimSpace(e.Title)
			if title == "" { title = e.ID }
			if i < pageSize {
				fmt.Fprintf(&details, "%d. %s\nID: %s\n", i+1, title, e.ID)
				if e.StreamURL != "" { fmt.Fprintf(&details, "Stream: %s\n", e.StreamURL) }
				details.WriteString("\n")
			}
			buttonTitle := title
			if len(buttonTitle) > 32 { buttonTitle = buttonTitle[:32] }
			rows = append(rows, []tg.KeyboardButtonClass{adminButton("🗑 "+buttonTitle, "del_m3u_"+e.ID)})
		}
		if len(result.Entries) > pageSize {
			fmt.Fprintf(&details, "Showing first %d entries. Use /m3u 2 for the next page.\n", pageSize)
		}
		details.WriteString("Tap a delete button below to remove an entry.")
		rows=append(rows,[]tg.KeyboardButtonClass{adminButton("⬅️ Back","home")})
		return sendAdmin(ctx,chatID,details.String(),adminMarkup(rows...))
	case data == "catalog":
		var result catalogResponse
		if err:=catalogRequest(http.MethodGet,"","",&result); err!=nil { return sendAdmin(ctx,chatID,"Catalog API error: "+err.Error(),adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Back","home")})) }
		rows:=[][]tg.KeyboardButtonClass{}
		for _,v:=range result.Videos { title:=v.Title; if title=="" {title=v.ID}; if len(title)>32 {title=title[:32]}; rows=append(rows,[]tg.KeyboardButtonClass{adminButton("🗑 "+title,"del_cat_"+v.ID)}) }
		rows=append(rows,[]tg.KeyboardButtonClass{adminButton("⬅️ Back","home")})
		return sendAdmin(ctx,chatID,fmt.Sprintf("📚 Catalog videos: %d\nTap an entry to delete it.",len(result.Videos)),adminMarkup(rows...))
	case strings.HasPrefix(data,"del_m3u_"):
		id:=strings.TrimPrefix(data,"del_m3u_"); rememberConfirmation("m3u-delete:"+id)
		return sendAdmin(ctx,chatID,"⚠️ Delete this M3U entry? This cannot be undone.",adminMarkup([]tg.KeyboardButtonClass{adminButton("✅ Confirm delete","confirm_m3u_"+id),adminButton("Cancel","m3u")}))
	case strings.HasPrefix(data,"confirm_m3u_"):
		id:=strings.TrimPrefix(data,"confirm_m3u_"); if !consumeConfirmation("m3u-delete:"+id) { return sendAdmin(ctx,chatID,"Confirmation expired. Reopen M3U list.",adminMarkup([]tg.KeyboardButtonClass{adminButton("M3U","m3u")})) }
		if err:=m3uRequest(http.MethodPost,"delete",id,nil); err!=nil {return sendAdmin(ctx,chatID,"Delete failed: "+err.Error(),nil)}
		return sendAdmin(ctx,chatID,"✅ M3U entry deleted.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Back to M3U","m3u"),adminButton("Home","home")}))
	case strings.HasPrefix(data,"del_cat_"):
		id:=strings.TrimPrefix(data,"del_cat_"); rememberConfirmation("catalog-delete:"+id)
		return sendAdmin(ctx,chatID,"⚠️ Delete this catalog video?",adminMarkup([]tg.KeyboardButtonClass{adminButton("✅ Confirm delete","confirm_cat_"+id),adminButton("Cancel","catalog")}))
	case strings.HasPrefix(data,"confirm_cat_"):
		id:=strings.TrimPrefix(data,"confirm_cat_"); if !consumeConfirmation("catalog-delete:"+id) {return sendAdmin(ctx,chatID,"Confirmation expired.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Catalog","catalog")}))}
		if err:=catalogRequest(http.MethodPost,"delete",id,nil); err!=nil {return sendAdmin(ctx,chatID,"Delete failed: "+err.Error(),nil)}
		return sendAdmin(ctx,chatID,"✅ Catalog video deleted.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Back to catalog","catalog"),adminButton("Home","home")}))

	}
	return sendAdmin(ctx,chatID,"Unknown action.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Home","home")}))
}

func rememberConfirmation(key string) {
	confirmations.Lock()
	defer confirmations.Unlock()
	confirmations.items[key] = time.Now().Add(2 * time.Minute)
}
func consumeConfirmation(key string) bool {
	confirmations.Lock()
	defer confirmations.Unlock()
	expiry, ok := confirmations.items[key]
	delete(confirmations.items, key)
	return ok && time.Now().Before(expiry)
}
func commandArgument(u *ext.Update) string {
	if u == nil { return "" }
	args := u.Args()
	if len(args) == 0 { return "" }
	return args[0]
}

func adminRequest(base, secret, method, action, id string, target any) error {
	base = strings.TrimRight(base, "/")
	if base == "" || secret == "" {
		return fmt.Errorf("admin URL and secret must be configured in Railway")
	}
	var body io.Reader
	if method == http.MethodPost {
		payload, _ := json.Marshal(map[string]string{"action": action, "id": id})
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, base, body)
	if err != nil { return err }
	req.Header.Set("Authorization", "Bearer "+secret)
	if method == http.MethodPost { req.Header.Set("Content-Type", "application/json") }
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("admin API returned HTTP %d", resp.StatusCode)
	}
	if target != nil {
		if err := json.NewDecoder(resp.Body).Decode(target); err != nil { return err }
	}
	return nil
}
func catalogRequest(method, action, id string, target any) error {
	return adminRequest(os.Getenv("CATALOG_ADMIN_URL"), os.Getenv("CATALOG_ADMIN_SECRET"), method, action, id, target)
}
func m3uRequest(method, action, id string, target any) error {
	return adminRequest(os.Getenv("M3U_ADMIN_URL"), os.Getenv("M3U_ADMIN_SECRET"), method, action, id, target)
}
func pageNumber(u *ext.Update) int {
	args := u.Args()
	if len(args) == 0 { return 1 }
	page, err := strconv.Atoi(args[0])
	if err != nil || page < 1 { return 1 }
	return page
}

func manageCatalog(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	var result catalogResponse
	if err := catalogRequest(http.MethodGet, "", "", &result); err != nil {
		return managementReply(ctx, u, "❌ "+err.Error())
	}
	if len(result.Videos) == 0 { return managementReply(ctx, u, "📚 ReelRelay catalog is empty.") }
	page := pageNumber(u)
	const pageSize = 10
	start := (page - 1) * pageSize
	if start >= len(result.Videos) { return managementReply(ctx, u, fmt.Sprintf("No catalog page %d. Total pages: %d.", page, (len(result.Videos)+pageSize-1)/pageSize)) }
	end := start + pageSize
	if end > len(result.Videos) { end = len(result.Videos) }
	var b strings.Builder
	fmt.Fprintf(&b, "📚 ReelRelay catalog · %d videos · page %d/%d\n\n", len(result.Videos), page, (len(result.Videos)+pageSize-1)/pageSize)
	for i := start; i < end; i++ {
		v := result.Videos[i]
		title := strings.TrimSpace(v.Title); if title == "" { title = "Untitled" }
		fmt.Fprintf(&b, "%d. %s\nID: %s\n\n", i+1, title, v.ID)
	}
	b.WriteString("Next: /catalog " + strconv.Itoa(page+1) + " · Delete: /catalogdelete ID")
	return managementReply(ctx, u, b.String())
}
func manageCatalogDelete(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	id := commandArgument(u)
	if id == "" { return managementReply(ctx, u, "Usage: /catalogdelete VIDEO_ID") }
	rememberConfirmation("catalog-delete:"+id)
	return managementReply(ctx, u, "⚠️ Confirm deleting catalog entry "+id+" with /catalogconfirm "+id+" (valid for 2 minutes).")
}
func manageCatalogConfirm(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	id := commandArgument(u)
	if id == "" { return managementReply(ctx, u, "Usage: /catalogconfirm VIDEO_ID") }
	if !consumeConfirmation("catalog-delete:"+id) { return managementReply(ctx, u, "❌ No matching pending confirmation, or it expired. Request again with /catalogdelete "+id) }
	if err := catalogRequest(http.MethodPost, "delete", id, nil); err != nil { return managementReply(ctx, u, "❌ Delete failed: "+err.Error()) }
	return managementReply(ctx, u, "✅ Catalog entry deleted: "+id)
}
func manageM3U(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	var result m3uResponse
	if err := m3uRequest(http.MethodGet, "", "", &result); err != nil { return managementReply(ctx, u, "❌ "+err.Error()) }
	if len(result.Entries) == 0 { return managementReply(ctx, u, "📺 M3U list is empty.") }
	page := pageNumber(u)
	const pageSize = 10
	start := (page - 1) * pageSize
	if start >= len(result.Entries) { return managementReply(ctx, u, fmt.Sprintf("No M3U page %d. Total pages: %d.", page, (len(result.Entries)+pageSize-1)/pageSize)) }
	end := start + pageSize
	if end > len(result.Entries) { end = len(result.Entries) }
	var b strings.Builder
	fmt.Fprintf(&b, "📺 Saved M3U links · %d entries · page %d/%d\n\n", len(result.Entries), page, (len(result.Entries)+pageSize-1)/pageSize)
	for i := start; i < end; i++ {
		entry := result.Entries[i]
		title := strings.TrimSpace(entry.Title); if title == "" { title = "Untitled" }
		fmt.Fprintf(&b, "%d. %s\nID: %s\n\n", i+1, title, entry.ID)
	}
	b.WriteString("Next: /m3u " + strconv.Itoa(page+1) + " · Delete: /m3udelete ID")
	return managementReply(ctx, u, b.String())
}
func manageM3UDelete(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	id := commandArgument(u)
	if id == "" { return managementReply(ctx, u, "Usage: /m3udelete VIDEO_ID") }
	rememberConfirmation("m3u-delete:"+id)
	return managementReply(ctx, u, "⚠️ Confirm deleting M3U entry "+id+" with /m3uconfirm "+id+" (valid for 2 minutes).")
}
func manageM3UConfirm(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	id := commandArgument(u)
	if id == "" { return managementReply(ctx, u, "Usage: /m3uconfirm VIDEO_ID") }
	if !consumeConfirmation("m3u-delete:"+id) { return managementReply(ctx, u, "❌ No matching pending confirmation, or it expired. Request again with /m3udelete "+id) }
	if err := m3uRequest(http.MethodPost, "delete", id, nil); err != nil { return managementReply(ctx, u, "❌ M3U delete failed: "+err.Error()) }
	return managementReply(ctx, u, "✅ M3U entry deleted: "+id)
}
