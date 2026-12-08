// Пакет bot — клиент Telegram. В нём нет собственных меню: каждое сообщение и
// клавиатура строятся из JSON BDUI, который возвращает основной API.
package bot

import (
	"strconv"
	"strings"
	"sync"

	"bdui-core/internal/model"
)

// KButton — inline-кнопка Telegram (с callback или URL).
type KButton struct {
	Text string
	Data string // callback_data
	URL  string
}

// View — представление RenderedScreen в Telegram.
type View struct {
	Text      string
	ParseMode string
	Keyboard  [][]KButton
}

// ActionRef — то, во что разрешается токен callback.
type ActionRef struct {
	Screen   string
	Version  int
	Variant  string
	ButtonID string
	Action   *model.Action
}

// Tokens сопоставляет короткие токены callback с действиями (Telegram ограничивает callback_data 64 байтами,
// что слишком мало для сериализованного действия). Ограниченная FIFO; вытесненный токен даёт «expired».
type Tokens struct {
	mu    sync.Mutex
	n     uint64
	m     map[string]ActionRef
	order []string
	max   int
}

func NewTokens(max int) *Tokens { return &Tokens{m: map[string]ActionRef{}, max: max} }

func (t *Tokens) Put(ref ActionRef) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n++
	key := "t" + strconv.FormatUint(t.n, 36)
	t.m[key] = ref
	t.order = append(t.order, key)
	if len(t.order) > t.max {
		delete(t.m, t.order[0])
		t.order = t.order[1:]
	}
	return key
}

func (t *Tokens) Get(key string) (ActionRef, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r, ok := t.m[key]
	return r, ok
}

const maxText = 4000

// ToView преобразует компоненты BDUI в сообщение Telegram: текстовые компоненты склеиваются,
// компоненты button_grid становятся рядами клавиатуры по `columns` кнопок.
func ToView(rs *model.RenderedScreen, tokens *Tokens) View {
	v := View{ParseMode: rs.ParseMode}
	var parts []string
	for _, c := range rs.Components {
		switch c.Type {
		case "text":
			parts = append(parts, c.Text)
		case "divider":
			parts = append(parts, "──────────")
		case "button_grid":
			cols := c.Columns
			if cols < 1 {
				cols = 2
			}
			var row []KButton
			for _, b := range c.Buttons {
				kb := KButton{Text: b.Text}
				if b.Action != nil && b.Action.Type == model.ActionURL && b.Action.URL != "" {
					kb.URL = b.Action.URL
				} else {
					kb.Data = tokens.Put(ActionRef{Screen: rs.Screen, Version: rs.Version, Variant: rs.Variant, ButtonID: b.ID, Action: b.Action})
				}
				row = append(row, kb)
				if len(row) == cols {
					v.Keyboard = append(v.Keyboard, row)
					row = nil
				}
			}
			if len(row) > 0 {
				v.Keyboard = append(v.Keyboard, row)
			}
		}
	}
	v.Text = strings.TrimSpace(strings.Join(parts, "\n"))
	if v.Text == "" {
		v.Text = "…"
	}
	if r := []rune(v.Text); len(r) > maxText {
		v.Text = string(r[:maxText-1]) + "…"
	}
	return v
}
