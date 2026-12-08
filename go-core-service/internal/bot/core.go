package bot

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"

	"bdui-core/internal/model"
	"bdui-core/internal/service"
)

const helpText = "Send me a link or any text to save it (I tag it automatically).\n" +
	"/menu – open the main menu\n/search &lt;keywords&gt; – search your items\n/note &lt;text&gt; – save a text note\n" +
	"Voice messages are saved as audio notes."

// Core — не зависящее от Telegram поведение бота, чтобы его можно было тестировать модульно.
type Core struct {
	Screens ScreenClient
	Svc     *service.Service
	Tokens  *Tokens

	mu    sync.Mutex
	state map[int64]string // пользователь -> ожидаемый режим ввода ("search" | "note")
}

func NewCore(sc ScreenClient, svc *service.Service) *Core {
	return &Core{Screens: sc, Svc: svc, Tokens: NewTokens(20000), state: map[int64]string{}}
}

func (c *Core) setState(uid int64, mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mode == "" {
		delete(c.state, uid)
	} else {
		c.state[uid] = mode
	}
}

func (c *Core) popState(uid int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.state[uid]
	delete(c.state, uid)
	return m
}

func (c *Core) screen(ctx context.Context, u service.TGUser, name string, params map[string]string) (View, error) {
	rs, err := c.Screens.Fetch(ctx, name, u.ID, u.FirstName, u.Username, params)
	if err != nil {
		return View{}, err
	}
	return ToView(rs, c.Tokens), nil
}

// OnText обрабатывает обычное текстовое сообщение или /команду.
func (c *Core) OnText(ctx context.Context, u service.TGUser, text string) (View, error) {
	text = strings.TrimSpace(text)
	cmd, arg := splitCommand(text)
	switch cmd {
	case "/start", "/menu":
		c.setState(u.ID, "")
		return c.screen(ctx, u, "main_menu", nil)
	case "/help":
		return View{Text: helpText, ParseMode: "HTML"}, nil
	case "/search":
		if arg == "" {
			c.setState(u.ID, "search")
			return View{Text: "What are you looking for? Send a few keywords.", ParseMode: "HTML"}, nil
		}
		return c.screen(ctx, u, "search_results", map[string]string{"q": arg})
	case "/note":
		if arg == "" {
			c.setState(u.ID, "note")
			return View{Text: "Send the text of your note.", ParseMode: "HTML"}, nil
		}
		return c.save(ctx, u, arg)
	}
	switch c.popState(u.ID) {
	case "search":
		return c.screen(ctx, u, "search_results", map[string]string{"q": text})
	}
	return c.save(ctx, u, text)
}

// OnVoice сохраняет голосовое сообщение как аудиозаметку.
func (c *Core) OnVoice(ctx context.Context, u service.TGUser, seconds int, caption string) (View, error) {
	b, err := c.Svc.SaveVoice(ctx, u, seconds, caption)
	if err != nil {
		return View{}, err
	}
	return c.savedCard(ctx, u, b)
}

func (c *Core) save(ctx context.Context, u service.TGUser, text string) (View, error) {
	if text == "" {
		return View{Text: helpText, ParseMode: "HTML"}, nil
	}
	b, err := c.Svc.Save(ctx, u, text)
	if err != nil {
		return View{}, err
	}
	return c.savedCard(ctx, u, b)
}

func (c *Core) savedCard(ctx context.Context, u service.TGUser, b *model.Bookmark) (View, error) {
	v, err := c.screen(ctx, u, "bookmark_card", map[string]string{"bookmark_id": strconv.FormatInt(b.ID, 10)})
	if err != nil {
		return View{}, err
	}
	v.Text = "✅ Saved!\n\n" + v.Text
	return v, nil
}

// CallbackResult — что должна сделать обвязка Telegram после нажатия кнопки.
type CallbackResult struct {
	View   *View  // отредактировать сообщение этим представлением (nil = оставить как есть)
	Toast  string // короткое всплывающее сообщение для пользователя
	Prompt string // если задано, отправить как новое сообщение (запрос текстового ввода)
}

// OnCallback определяет нажатую кнопку, записывает клик и выполняет её действие.
func (c *Core) OnCallback(ctx context.Context, u service.TGUser, token string) (CallbackResult, error) {
	ref, ok := c.Tokens.Get(token)
	if !ok {
		return CallbackResult{Toast: "This button has expired — send /menu"}, nil
	}
	if err := c.Svc.RecordClick(ctx, u, ref.Screen, ref.Version, ref.Variant, ref.ButtonID); err != nil {
		log.Printf("record click: %v", err) // сбои аналитики никогда не блокируют пользователя
	}
	return c.exec(ctx, u, ref.Action)
}

func (c *Core) exec(ctx context.Context, u service.TGUser, a *model.Action) (CallbackResult, error) {
	if a == nil {
		return CallbackResult{}, nil
	}
	switch a.Type {
	case model.ActionNavigate:
		v, err := c.screen(ctx, u, a.Screen, a.Params)
		if err != nil {
			return CallbackResult{}, err
		}
		return CallbackResult{View: &v}, nil
	case model.ActionCallback:
		if err := c.Svc.Callback(ctx, u, a.Name, a.Params); err != nil {
			return CallbackResult{Toast: "Action failed"}, err
		}
		next := a.Then
		if next == nil {
			next = &model.Action{Type: model.ActionNavigate, Screen: "main_menu"}
		}
		res, err := c.exec(ctx, u, next)
		if res.Toast == "" {
			res.Toast = "Done"
		}
		return res, err
	case model.ActionPrompt:
		c.setState(u.ID, a.Mode)
		return CallbackResult{Prompt: a.Text}, nil
	case model.ActionURL:
		return CallbackResult{Toast: a.URL}, nil
	}
	return CallbackResult{}, fmt.Errorf("unknown action type %q", a.Type)
}

func splitCommand(text string) (cmd, arg string) {
	if !strings.HasPrefix(text, "/") {
		return "", text
	}
	parts := strings.SplitN(text, " ", 2)
	cmd = strings.ToLower(parts[0])
	if i := strings.IndexByte(cmd, '@'); i >= 0 { // /menu@MyBot
		cmd = cmd[:i]
	}
	if len(parts) == 2 {
		arg = strings.TrimSpace(parts[1])
	}
	return cmd, arg
}
