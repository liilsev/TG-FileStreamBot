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
	d.AddHandler(handlers.NewCallbackQuery(filters.CallbackQuery.Prefix("adm_"), manageCallback))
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
func managePanel(ctx *ext.Context, u *ext.Update) error {
	if !isManagementAdmin(u) { return dispatcher.EndGroups }
	markup := adminMarkup(
		[]tg.KeyboardButtonClass{adminButton("📺 M3U links","m3u"), adminButton("📚 ReelRelay catalog","catalog")},
		[]tg.KeyboardButtonClass{adminButton("📂 GOATED playlists","playlists"), adminButton("🧹 Clean GOATED playlists","clean_menu")},
		[]tg.KeyboardButtonClass{adminButton("🧹 Clear M3U","ask_m3uclear"), adminButton("🧹 Clear catalog","ask_catalogclear")},
		[]tg.KeyboardButtonClass{adminButton("🚨 Clear both","ask_clearboth")},
	)
	_, err := ctx.Reply(u, ext.ReplyTextString("🛠 FileStreamBot Admin Panel\nChoose what to manage:"), &ext.ReplyOpts{Markup:markup})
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
		return sendAdmin(ctx, chatID, "📂 GOATED playlists\nChoose a playlist to inspect:", playlistCategoryButtons("view_cat"))
	case strings.HasPrefix(data, "view_cat_"):
		category := strings.TrimPrefix(data, "view_cat_")
		if category != "short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		body, markup := renderPlaylistEntries(entries, category, "view")
		return sendAdmin(ctx, chatID, body, markup)
	case data == "clean_menu":
		playlistSelection.Lock()
		delete(playlistSelection.entries, chatID)
		delete(playlistSelection.category, chatID)
		playlistSelection.Unlock()
		return sendAdmin(ctx, chatID, "🧹 Clean GOATED playlists\nChoose a playlist:", playlistCategoryButtons("clean_cat"))
	case strings.HasPrefix(data, "clean_cat_"):
		category := strings.TrimPrefix(data, "clean_cat_")
		if category != "short_drama" && category != "vod" && category != "music" { return sendAdmin(ctx, chatID, "Invalid playlist.", nil) }
		entries, err := getPlaylistCategory(category)
		if err != nil { return sendAdmin(ctx, chatID, "❌ Could not load playlist: "+err.Error(), nil) }
		playlistSelection.Lock()
		playlistSelection.entries[chatID] = entries
		playlistSelection.category[chatID] = category
		playlistSelection.Unlock()
		body, markup := renderPlaylistEntries(entries, category, "clean")
		return sendAdmin(ctx, chatID, body, markup)
	case strings.HasPrefix(data, "clean_delete_"):
		category := strings.TrimPrefix(data, "clean_delete_")
		playlistSelection.Lock()
		entries, ok := playlistSelection.entries[chatID]
		current := playlistSelection.category[chatID]
		playlistSelection.Unlock()
		if !ok || current != category || len(entries) == 0 { return sendAdmin(ctx, chatID, "Playlist is empty or expired. Open Clean again.", adminMarkup([]tg.KeyboardButtonClass{adminButton("Clean playlists","clean_menu")})) }
		return sendAdmin(ctx, chatID, fmt.Sprintf("✍️ Send the video numbers to delete from %s.\n\nExample: 1-2-8-10\n\nOnly those numbered entries will be deleted.", playlistCategoryName(category)), adminMarkup([]tg.KeyboardButtonClass{adminButton("⬅️ Cancel","clean_menu")}))
	case strings.HasPrefix(data, "clean_mode_telegram_"):
		return sendAdmin(ctx, chatID, "⚠️ Telegram-file cleanup is not available yet: the playlist records do not contain the original Telegram chat/message IDs. Nothing was deleted from Telegram. Choose Playlist only instead.", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("🧹 Playlist only","clean_mode_playlist_"+strings.TrimPrefix(data,"clean_mode_telegram_"))},
			[]tg.KeyboardButtonClass{adminButton("⬅️ Back","clean_menu")}))
	case strings.HasPrefix(data, "clean_mode_playlist_"):
		category := strings.TrimPrefix(data, "clean_mode_playlist_")
		if category != "short_drama" && category != "vod" && category != "music" && category != "all" { return sendAdmin(ctx, chatID, "Invalid category.", nil) }
		rememberConfirmation("goated-clean:"+category)
		label := map[string]string{"short_drama":"Short Drama","vod":"VOD","music":"Music","all":"ALL GOATED categories"}[category]
		return sendAdmin(ctx, chatID, "⚠️ Confirm deleting "+label+" entries from GOATED playlists only? Original Telegram files will remain untouched.", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("✅ CONFIRM CLEAN","clean_confirm_"+category)},
			[]tg.KeyboardButtonClass{adminButton("Cancel","clean_menu")}))
	case strings.HasPrefix(data, "clean_confirm_"):
		category := strings.TrimPrefix(data, "clean_confirm_")
		if category != "short_drama" && category != "vod" && category != "music" && category != "all" { return sendAdmin(ctx, chatID, "Invalid category.", nil) }
		if !consumeConfirmation("goated-clean:"+category) { return sendAdmin(ctx, chatID, "Confirmation expired. Nothing was deleted.", adminMarkup([]tg.KeyboardButtonClass{adminButton("Cleanup menu","clean_menu")})) }
		var err error
		if category == "all" { err = m3uRequest(http.MethodPost, "clear", "", nil) } else { err = m3uCategoryClear(category) }
		if err != nil { return sendAdmin(ctx, chatID, "❌ Cleanup failed: "+err.Error(), adminMarkup([]tg.KeyboardButtonClass{adminButton("Home","home")})) }
		return sendAdmin(ctx, chatID, "✅ Playlist cleanup completed for "+category+". Telegram files were not touched.", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("Clean another category","clean_menu")},
			[]tg.KeyboardButtonClass{adminButton("Home","home")}))
	case data == "home":
		return sendAdmin(ctx, chatID, "🛠 FileStreamBot Admin Panel", adminMarkup(
			[]tg.KeyboardButtonClass{adminButton("📺 M3U links","m3u"),adminButton("📚 ReelRelay catalog","catalog")},
			[]tg.KeyboardButtonClass{adminButton("📂 GOATED playlists","playlists"), adminButton("🧹 Clean GOATED playlists","clean_menu")},
			[]tg.KeyboardButtonClass{adminButton("🧹 Clear M3U","ask_m3uclear"),adminButton("🧹 Clear catalog","ask_catalogclear")},
			[]tg.KeyboardButtonClass{adminButton("🚨 Clear both","ask_clearboth")}))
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
	case strings.HasPrefix(data,"ask_"):
		key:=strings.TrimPrefix(data,"ask_"); rememberConfirmation(key)
		label:=map[string]string{"m3uclear":"all M3U links","catalogclear":"the entire ReelRelay catalog","clearboth":"both the M3U links and ReelRelay catalog"}[key]
		return sendAdmin(ctx,chatID,"⚠️ Confirm clearing "+label+"?",adminMarkup([]tg.KeyboardButtonClass{adminButton("YES, CLEAR","confirm_"+key),adminButton("Cancel","home")}))
	case strings.HasPrefix(data,"confirm_"):
		key:=strings.TrimPrefix(data,"confirm_"); if !consumeConfirmation(key) {return sendAdmin(ctx,chatID,"Confirmation expired. Nothing was deleted.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Home","home")}))}
		var err error
		switch key {case "m3uclear":err=m3uRequest(http.MethodPost,"clear","",nil);case "catalogclear":err=catalogRequest(http.MethodPost,"clear","",nil);case "clearboth":err=m3uRequest(http.MethodPost,"clear","",nil);if err==nil {err=catalogRequest(http.MethodPost,"clear","",nil)}}
		if err!=nil {return sendAdmin(ctx,chatID,"Clear failed: "+err.Error(),adminMarkup([]tg.KeyboardButtonClass{adminButton("Home","home")}))}
		return sendAdmin(ctx,chatID,"✅ Cleanup completed.",adminMarkup([]tg.KeyboardButtonClass{adminButton("Home","home")}))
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
func m3uCategoryClear(category string) error {
	base := strings.TrimRight(os.Getenv("M3U_ADMIN_URL"), "/")
	secret := os.Getenv("M3U_ADMIN_SECRET")
	if base == "" || secret == "" { return fmt.Errorf("M3U admin URL and secret must be configured in Railway") }
	payload, _ := json.Marshal(map[string]string{"action":"clear_category", "category":category})
	req, err := http.NewRequest(http.MethodPost, base, bytes.NewReader(payload))
	if err != nil { return err }
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout:20*time.Second}).Do(req)
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { return fmt.Errorf("admin API returned HTTP %d", resp.StatusCode) }
	return nil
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
