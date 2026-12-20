package commands

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/utils"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/storage"
	"github.com/gotd/td/tg"
)

func (m *command) LoadStart(dispatcher dispatcher.Dispatcher) {
	log := m.log.Named("start")
	defer log.Sugar().Info("Loaded")
	dispatcher.AddHandler(handlers.NewCommand("start", start))
}

func start(ctx *ext.Context, u *ext.Update) error {
	chatId := u.EffectiveChat().GetID()
	peerChatId := ctx.PeerStorage.GetPeerById(chatId)
	if peerChatId.Type != int(storage.TypeUser) {
		return dispatcher.EndGroups
	}
	if len(config.ValueOf.AllowedUsers) != 0 && !utils.Contains(config.ValueOf.AllowedUsers, chatId) {
		ctx.Reply(u, ext.ReplyTextString("You are not allowed to use this bot."), nil)
		return dispatcher.EndGroups
	}
	message := "Hi, send me any file to get a direct streamable link to that file."
	var markup tg.ReplyMarkupClass
	if chatId == 6249293492 {
		markup = &tg.ReplyKeyboardMarkup{
			Rows: []tg.KeyboardButtonRow{
				{Buttons: []tg.KeyboardButtonClass{&tg.KeyboardButton{Text: "Manage All Playlists"}}},
				{Buttons: []tg.KeyboardButtonClass{&tg.KeyboardButton{Text: "/manage"}, &tg.KeyboardButton{Text: "/catalog"}}},
			},
			Resize: true,
		}
	}
	ctx.Reply(u, ext.ReplyTextString(message), &ext.ReplyOpts{Markup: markup})
	return dispatcher.EndGroups
}
