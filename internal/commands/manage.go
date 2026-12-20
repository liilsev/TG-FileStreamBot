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
	"github.com/celestix/gotgproto/ext"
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
	d.AddHandler(handlers.NewCommand("catalog", manageCatalog))
	d.AddHandler(handlers.NewCommand("catalogdelete", manageCatalogDelete))
	d.AddHandler(handlers.NewCommand("catalogconfirm", manageCatalogConfirm))
	d.AddHandler(handlers.NewCommand("catalogclear", manageCatalogClear))
	d.AddHandler(handlers.NewCommand("catalogclearconfirm", manageCatalogClearConfirm))
	d.AddHandler(handlers.NewCommand("m3u", manageM3U))
	d.AddHandler(handlers.NewCommand("m3udelete", manageM3UDelete))
	d.AddHandler(handlers.NewCommand("m3uconfirm", manageM3UConfirm))
	d.AddHandler(handlers.NewCommand("m3uclear", manageM3UClear))
	d.AddHandler(handlers.NewCommand("m3uclearconfirm", manageM3UClearConfirm))
	d.AddHandler(handlers.NewCommand("clearboth", manageClearBoth))
	d.AddHandler(handlers.NewCommand("clearbothconfirm", manageClearBothConfirm))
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

func managePanel(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	return managementReply(ctx, u, "🛠 FileStreamBot admin panel\n\n📚 /catalog — browse ReelRelay catalog\n🗑 /catalogdelete ID — request video deletion\n🧹 /catalogclear — request catalog clear\n\n📺 /m3u — browse saved M3U links\n🗑 /m3udelete ID — request link deletion\n🧹 /m3uclear — request M3U clear\n⚠️ /clearboth — request clearing both stores\n\nDestructive actions require a matching confirmation command within 2 minutes.")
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
func manageCatalogClear(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	rememberConfirmation("catalog-clear")
	return managementReply(ctx, u, "⚠️ This deletes every ReelRelay catalog entry. Confirm with /catalogclearconfirm within 2 minutes.")
}
func manageCatalogClearConfirm(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	if !consumeConfirmation("catalog-clear") { return managementReply(ctx, u, "❌ No pending catalog-clear confirmation, or it expired. Use /catalogclear first.") }
	if err := catalogRequest(http.MethodPost, "clear", "", nil); err != nil { return managementReply(ctx, u, "❌ Catalog clear failed: "+err.Error()) }
	return managementReply(ctx, u, "✅ ReelRelay catalog cleared.")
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
func manageM3UClear(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	rememberConfirmation("m3u-clear")
	return managementReply(ctx, u, "⚠️ This deletes every saved M3U link. Confirm with /m3uclearconfirm within 2 minutes.")
}
func manageM3UClearConfirm(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	if !consumeConfirmation("m3u-clear") { return managementReply(ctx, u, "❌ No pending M3U-clear confirmation, or it expired. Use /m3uclear first.") }
	if err := m3uRequest(http.MethodPost, "clear", "", nil); err != nil { return managementReply(ctx, u, "❌ M3U clear failed: "+err.Error()) }
	return managementReply(ctx, u, "✅ M3U list cleared.")
}
func manageClearBoth(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	rememberConfirmation("clear-both")
	return managementReply(ctx, u, "🚨 This deletes ALL saved M3U links AND the entire ReelRelay catalog. Confirm with /clearbothconfirm within 2 minutes.")
}
func manageClearBothConfirm(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	if !consumeConfirmation("clear-both") { return managementReply(ctx, u, "❌ No pending clear-both confirmation, or it expired. Use /clearboth first.") }
	if err := m3uRequest(http.MethodPost, "clear", "", nil); err != nil { return managementReply(ctx, u, "❌ M3U clear failed; catalog was not touched: "+err.Error()) }
	if err := catalogRequest(http.MethodPost, "clear", "", nil); err != nil { return managementReply(ctx, u, "⚠️ M3U was cleared, but catalog clear failed: "+err.Error()) }
	return managementReply(ctx, u, "✅ Both M3U links and ReelRelay catalog have been cleared.")
}
