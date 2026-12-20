package commands

import (
	"fmt"
	"strings"

	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/m3u"
	"EverythingSuckz/fsb/internal/utils"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/storage"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/tg"
)

func (m *command) LoadStream(dispatcher dispatcher.Dispatcher) {
	log := m.log.Named("start")
	defer log.Sugar().Info("Loaded")
	dispatcher.AddHandler(
		handlers.NewMessage(nil, sendLink),
	)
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

	// Only publish videos posted directly into the configured vault.
	// The ReelRelay ID is the stable deduplication key in Cloudflare KV.
	if chatId == config.ValueOf.LogChannelID && strings.HasPrefix(file.MimeType, "video/") {
		videoID := m3u.ExtractVideoID(caption)
		if videoID == "" {
			utils.Logger.Warn("Skipping M3U publish: vault video caption has no ReelRelay ID")
		} else {
			// ReelRelay stores the original video title as the first caption line.
			// Prefer it over Telegram's sanitized upload filename (which may contain
			// underscores or other filesystem-safe substitutions).
			title := ""
			if caption != "" {
				lines := strings.SplitN(caption, "\n", 2)
				if len(lines) > 0 {
					title = strings.TrimSpace(lines[0])
					// Hashtags are metadata, not part of the displayed title.
					if i := strings.Index(title, "#"); i >= 0 {
						title = strings.TrimSpace(title[:i])
					}
				}
			}
			if title == "" {
				title = strings.TrimSpace(file.FileName)
			}
			if title == "" {
				title = videoID
			}
			descriptionLines := make([]string, 0)
			captionLines := strings.Split(caption, "\n")
			for i, line := range captionLines {
				if i == 0 {
					continue
				}
				line = strings.TrimSpace(line)
				lower := strings.ToLower(line)
				if line == "" || strings.Contains(lower, "id:") || strings.HasPrefix(line, "#") {
					continue
				}
				descriptionLines = append(descriptionLines, line)
			}
			description := strings.Join(descriptionLines, "\n")
			category := m3u.ExtractCategory(caption)
			if category == "" {
				utils.Logger.Sugar().Warnf("Skipping M3U publish for %s: caption has no recognized Type/Category or category hashtag", videoID)
			} else if err := m3u.Publish(videoID, title, category, description, link, file.FileName, file.FileSize, file.MimeType); err != nil {
				utils.Logger.Sugar().Warnf("Failed to publish video %s to Cloudflare M3U: %v", videoID, err)
			} else {
				utils.Logger.Sugar().Infof("Published video %s to Cloudflare M3U", videoID)
			}
		}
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

	row := tg.KeyboardButtonRow{
		Buttons: []tg.KeyboardButtonClass{
			&tg.KeyboardButtonURL{
				Text: "▶️ Watch / Stream",
				URL:  link,
			},
		},
	}
	markup := &tg.ReplyInlineMarkup{Rows: []tg.KeyboardButtonRow{row}}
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
	}
	return dispatcher.EndGroups
}
