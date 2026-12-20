package commands

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/m3u"
	"EverythingSuckz/fsb/internal/utils"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/dispatcher/handlers/filters"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/storage"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/tg"
)

func (m *command) LoadStream(dispatcher dispatcher.Dispatcher) {
	log := m.log.Named("start")
	defer log.Sugar().Info("Loaded")
	dispatcher.AddHandler(handlers.NewMessage(nil, sendLink))
	dispatcher.AddHandler(handlers.NewCallbackQuery(filters.CallbackQuery.Prefix("upl_"), chooseUploadPlaylist))
}

func supportedMediaFilter(m *types.Message) (bool, error) {
	if m.Media == nil {
		return false, dispatcher.EndGroups
	}
	switch m.Media.(type) {
	case *tg.MessageMediaDocument:
		return true, nil
	case *tg.MessageMediaPhoto:
		return true, nil
	case tg.MessageMediaClass:
		return false, dispatcher.EndGroups
	default:
		return false, nil
	}
}

func humanFileSize(size int64) string {
	if size <= 0 {
		return "Unknown"
	}
	const unit = int64(1024)
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := unit, 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(size)/float64(div), "KMGTPE"[exp])
}

func mediaKind(mimeType string) string {
	switch {
	case strings.HasPrefix(mimeType, "video/"):
		return "Video"
	case strings.HasPrefix(mimeType, "audio/"):
		return "Audio"
	case strings.Contains(mimeType, "pdf"):
		return "PDF document"
	case strings.HasPrefix(mimeType, "image/"):
		return "Image"
	default:
		if mimeType == "" {
			return "Media file"
		}
		return mimeType
	}
}

type playlistUpload struct { videoID, title, description, streamURL, fileName, mimeType string; fileSize int64 }
var pendingPlaylistUploads = struct { sync.Mutex; items map[string]playlistUpload }{items: make(map[string]playlistUpload)}
const uploadPlaylistAdminID int64 = 6249293492
func uploadKey(chatID int64, messageID int) string { return fmt.Sprintf("%d:%d", chatID, messageID) }
func chooseUploadPlaylist(ctx *ext.Context, u *ext.Update) error {
 if u == nil || u.CallbackQuery == nil { return nil }; q := u.CallbackQuery
 if u.EffectiveUser() == nil || u.EffectiveUser().ID != uploadPlaylistAdminID { _, _ = ctx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{QueryID:q.QueryID, Message:"Only the bot admin can choose."}); return dispatcher.EndGroups }
 data := strings.TrimPrefix(string(q.Data), "upl_"); sep := strings.LastIndex(data, "_"); if sep <= 0 { return dispatcher.EndGroups }
 category := data[:sep]; messageID, err := strconv.Atoi(data[sep+1:]); if err != nil || messageID <= 0 { return dispatcher.EndGroups }
 if category != "short_drama" && category != "vod" && category != "music" { return dispatcher.EndGroups }
 chatID := u.EffectiveChat().GetID(); key := uploadKey(chatID, messageID)
 pendingPlaylistUploads.Lock(); upload, ok := pendingPlaylistUploads.items[key]; pendingPlaylistUploads.Unlock()
 if !ok { _, _ = ctx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{QueryID:q.QueryID, Message:"Upload expired. Please upload again."}); return dispatcher.EndGroups }
 _, _ = ctx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{QueryID:q.QueryID, Message:"Adding to playlist..."})
 if err := m3u.Publish(upload.videoID, upload.title, category, upload.description, upload.streamURL, upload.fileName, upload.fileSize, upload.mimeType); err != nil { _, _ = ctx.SendMessage(chatID, &tg.MessagesSendMessageRequest{Message:"❌ Playlist update failed: "+err.Error()}); return dispatcher.EndGroups }
 pendingPlaylistUploads.Lock(); delete(pendingPlaylistUploads.items,key); pendingPlaylistUploads.Unlock()
 names := map[string]string{"short_drama":"Short Drama", "vod":"VOD", "music":"Music"}
 _, _ = ctx.SendMessage(chatID, &tg.MessagesSendMessageRequest{Message:"✅ Added to "+names[category]+": "+upload.title}); return dispatcher.EndGroups
}

func sendLink(ctx *ext.Context, u *ext.Update) error {
	chatId := u.EffectiveChat().GetID()
	peerChatId := ctx.PeerStorage.GetPeerById(chatId)

	// Private-chat allowlists apply to users only. Channel posts are
	// intentionally accepted so the bot can generate links for channel media.
	if peerChatId.Type == int(storage.TypeUser) &&
		len(config.ValueOf.AllowedUsers) != 0 &&
		!utils.Contains(config.ValueOf.AllowedUsers, chatId) {
		ctx.Reply(u, ext.ReplyTextString("You are not allowed to use this bot."), nil)
		return dispatcher.EndGroups
	}

	supported, err := supportedMediaFilter(u.EffectiveMessage)
	if err != nil {
		return err
	}
	if !supported {
		ctx.Reply(u, ext.ReplyTextString("Sorry, this message type is unsupported."), nil)
		return dispatcher.EndGroups
	}

	var messageID int
	var media tg.MessageMediaClass
	var caption string

	// When the incoming post is already in LOG_CHANNEL (the Telegram vault),
	// use it in place. This avoids forwarding/uploading a second Telegram copy.
	if chatId == config.ValueOf.LogChannelID {
		messageID = u.EffectiveMessage.ID
		media = u.EffectiveMessage.Media
		caption = u.EffectiveMessage.Message.Message
	} else {
		update, err := utils.ForwardMessages(ctx, chatId, config.ValueOf.LogChannelID, u.EffectiveMessage.ID)
		if err != nil {
			utils.Logger.Sugar().Error(err)
			ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
			return dispatcher.EndGroups
		}
		if len(update.Updates) < 2 {
			ctx.Reply(u, ext.ReplyTextString("Error - unexpected update structure from Telegram"), nil)
			return dispatcher.EndGroups
		}
		msgIDUpdate, ok := update.Updates[0].(*tg.UpdateMessageID)
		if !ok {
			ctx.Reply(u, ext.ReplyTextString("Error - unexpected update type"), nil)
			return dispatcher.EndGroups
		}
		messageID = msgIDUpdate.ID
		newMsg, ok := update.Updates[1].(*tg.UpdateNewChannelMessage)
		if !ok {
			ctx.Reply(u, ext.ReplyTextString("Error - unexpected channel message update"), nil)
			return dispatcher.EndGroups
		}
		msg, ok := newMsg.Message.(*tg.Message)
		if !ok {
			ctx.Reply(u, ext.ReplyTextString("Error - unexpected message type"), nil)
			return dispatcher.EndGroups
		}
		media = msg.Media
		caption = msg.Message
	}

	file, err := utils.FileFromMedia(media)
	if err != nil {
		ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
		return dispatcher.EndGroups
	}
	fullHash := utils.PackFile(file.FileName, file.FileSize, file.MimeType, file.ID)
	hash := utils.GetShortHash(fullHash)
	link := fmt.Sprintf("%s/stream/%d?hash=%s", config.ValueOf.Host, messageID, hash)

	// Ask the admin which playlist this vault video belongs to.
	var pending *playlistUpload
	if chatId == config.ValueOf.LogChannelID && strings.HasPrefix(file.MimeType, "video/") {
		videoID := m3u.ExtractVideoID(caption)
		if videoID != "" {
			title := ""
			if caption != "" { lines := strings.SplitN(caption, "\n", 2); title = strings.TrimSpace(lines[0]); if i := strings.Index(title, "#"); i >= 0 { title = strings.TrimSpace(title[:i]) } }
			if title == "" { title = strings.TrimSpace(file.FileName) }; if title == "" { title = videoID }
			desc := []string{}
			for i, line := range strings.Split(caption, "\n") { if i == 0 { continue }; line = strings.TrimSpace(line); low := strings.ToLower(line); if line == "" || strings.Contains(low,"id:") || strings.HasPrefix(line,"#") || strings.HasPrefix(low,"type:") || strings.HasPrefix(low,"category:") { continue }; desc = append(desc,line) }
			pending = &playlistUpload{videoID:videoID,title:title,description:strings.Join(desc,"\n"),streamURL:link,fileName:file.FileName,fileSize:file.FileSize,mimeType:file.MimeType}
		} else { utils.Logger.Warn("Skipping playlist selection: vault video caption has no ReelRelay ID") }
	}

	name := strings.TrimSpace(file.FileName)
	if name == "" {
		name = "Telegram media"
	}
	info := fmt.Sprintf(
		"🎬 %s\n\n📄 Name: %s\n💾 Size: %s\n📁 Type: %s\n\nYour streaming link is ready.",
		mediaKind(file.MimeType),
		name,
		humanFileSize(file.FileSize),
		mediaKind(file.MimeType),
	)

	rows := []tg.KeyboardButtonRow{{Buttons: []tg.KeyboardButtonClass{&tg.KeyboardButtonURL{Text:"▶️ Watch / Stream", URL:link}}}}
	if pending != nil {
		rows = append(rows, tg.KeyboardButtonRow{Buttons: []tg.KeyboardButtonClass{
			&tg.KeyboardButtonCallback{Text:"🎭 Short Drama", Data:[]byte(fmt.Sprintf("upl_short_drama_%d",messageID))},
			&tg.KeyboardButtonCallback{Text:"🎬 VOD", Data:[]byte(fmt.Sprintf("upl_vod_%d",messageID))},
			&tg.KeyboardButtonCallback{Text:"🎵 Music", Data:[]byte(fmt.Sprintf("upl_music_%d",messageID))},
		}})
	}
	markup := &tg.ReplyInlineMarkup{Rows:rows}
	opts := &ext.ReplyOpts{
		Markup:           markup,
		NoWebpage:        true,
		ReplyToMessageId: u.EffectiveMessage.ID,
	}
	if strings.Contains(link, "http://localhost") {
		opts.Markup = nil
		info += "\n\n" + link
	}
	_, err = ctx.Reply(u, ext.ReplyTextString(info), opts)
	if err != nil {
		utils.Logger.Sugar().Error(err)
		ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
	} else if pending != nil {
		pendingPlaylistUploads.Lock()
		pendingPlaylistUploads.items[uploadKey(chatId, messageID)] = *pending
		pendingPlaylistUploads.Unlock()
	}
	return dispatcher.EndGroups
}
