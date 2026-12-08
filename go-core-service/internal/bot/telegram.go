package bot

import (
	"context"
	"log"
	"time"

	"bdui-core/internal/service"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Run запускает long-polling и блокируется, пока ctx не будет отменён.
func Run(ctx context.Context, token string, core *Core) error {
	api, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return err
	}
	log.Printf("telegram bot @%s started", api.Self.UserName)
	cfg := tgbotapi.NewUpdate(0)
	cfg.Timeout = 30
	updates := api.GetUpdatesChan(cfg)
	defer api.StopReceivingUpdates()

	for {
		select {
		case <-ctx.Done():
			return nil
		case up := <-updates:
			go handle(ctx, api, core, up)
		}
	}
}

func handle(parent context.Context, api *tgbotapi.BotAPI, core *Core, up tgbotapi.Update) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()

	switch {
	case up.Message != nil && up.Message.From != nil:
		m := up.Message
		u := service.TGUser{ID: m.From.ID, Username: m.From.UserName, FirstName: m.From.FirstName}
		var v View
		var err error
		switch {
		case m.Voice != nil:
			v, err = core.OnVoice(ctx, u, m.Voice.Duration, m.Caption)
		case m.Text != "":
			v, err = core.OnText(ctx, u, m.Text)
		default:
			return
		}
		if err != nil {
			log.Printf("message from %d: %v", u.ID, err)
			v = View{Text: "Something went wrong, please try again."}
		}
		msg := tgbotapi.NewMessage(m.Chat.ID, v.Text)
		msg.ParseMode = v.ParseMode
		msg.DisableWebPagePreview = true
		if kb := keyboard(v); kb != nil {
			msg.ReplyMarkup = *kb
		}
		if _, err := api.Send(msg); err != nil {
			log.Printf("send: %v", err)
		}

	case up.CallbackQuery != nil:
		cq := up.CallbackQuery
		u := service.TGUser{ID: cq.From.ID, Username: cq.From.UserName, FirstName: cq.From.FirstName}
		res, err := core.OnCallback(ctx, u, cq.Data)
		if err != nil {
			log.Printf("callback from %d: %v", u.ID, err)
			res.Toast = "Something went wrong"
		}
		if _, err := api.Request(tgbotapi.NewCallback(cq.ID, res.Toast)); err != nil {
			log.Printf("answer callback: %v", err)
		}
		if cq.Message == nil {
			return
		}
		if res.View != nil {
			edit := tgbotapi.NewEditMessageText(cq.Message.Chat.ID, cq.Message.MessageID, res.View.Text)
			edit.ParseMode = res.View.ParseMode
			edit.DisableWebPagePreview = true
			if kb := keyboard(*res.View); kb != nil {
				edit.ReplyMarkup = kb
			}
			if _, err := api.Send(edit); err != nil {
				log.Printf("edit: %v", err)
			}
		}
		if res.Prompt != "" {
			if _, err := api.Send(tgbotapi.NewMessage(cq.Message.Chat.ID, res.Prompt)); err != nil {
				log.Printf("prompt: %v", err)
			}
		}
	}
}

func keyboard(v View) *tgbotapi.InlineKeyboardMarkup {
	if len(v.Keyboard) == 0 {
		return nil
	}
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, r := range v.Keyboard {
		var row []tgbotapi.InlineKeyboardButton
		for _, b := range r {
			if b.URL != "" {
				row = append(row, tgbotapi.NewInlineKeyboardButtonURL(b.Text, b.URL))
			} else {
				row = append(row, tgbotapi.NewInlineKeyboardButtonData(b.Text, b.Data))
			}
		}
		rows = append(rows, row)
	}
	kb := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &kb
}
