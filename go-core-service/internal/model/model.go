// Пакет model содержит общие доменные типы: документы экранов BDUI (MongoDB),
// отрисованные экраны (ответ REST) и реляционные сущности (PostgreSQL).
package model

import "time"

// ---------- Документ экрана BDUI (хранится в MongoDB `ui_screens`) ----------

// Screen — одна версия одного варианта экрана интерфейса.
type Screen struct {
	Name        string    `bson:"name" json:"name"`
	Version     int       `bson:"version" json:"version"`
	Variant     string    `bson:"variant" json:"variant"` // "default", "B", ...
	Status      string    `bson:"status" json:"status"`   // draft | published | archived
	Description string    `bson:"description,omitempty" json:"description,omitempty"`
	Layout      Layout    `bson:"layout" json:"layout"`
	CreatedBy   string    `bson:"created_by,omitempty" json:"created_by,omitempty"`
	CreatedAt   time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt   time.Time `bson:"updated_at" json:"updated_at"`
}

// Layout — дерево виджетов экрана.
type Layout struct {
	ParseMode string  `bson:"parse_mode,omitempty" json:"parse_mode,omitempty"` // HTML (по умолчанию)
	Blocks    []Block `bson:"blocks" json:"blocks"`
}

// Типы блоков.
const (
	BlockText         = "text"          // статический текст с шаблонами
	BlockButtonGrid   = "button_grid"   // статические кнопки
	BlockBookmarkList = "bookmark_list" // динамический: закладки из PostgreSQL
	BlockTagList      = "tag_list"      // динамический: теги из PostgreSQL
	BlockGroup        = "group"         // контейнер; дочерние элементы отрисовываются по порядку
	BlockDivider      = "divider"
)

// Block — узел дерева виджетов. Какие поля важны, зависит от Type.
type Block struct {
	ID       string   `bson:"id" json:"id"`
	Type     string   `bson:"type" json:"type"`
	Text     string   `bson:"text,omitempty" json:"text,omitempty"`
	Columns  int      `bson:"columns,omitempty" json:"columns,omitempty"`
	Buttons  []Button `bson:"buttons,omitempty" json:"buttons,omitempty"`
	Children []Block  `bson:"children,omitempty" json:"children,omitempty"`

	// Динамические блоки-списки.
	Source     *Source `bson:"source,omitempty" json:"source,omitempty"`
	ItemText   string  `bson:"item_text,omitempty" json:"item_text,omitempty"`
	ItemAction *Action `bson:"item_action,omitempty" json:"item_action,omitempty"`
	Empty      string  `bson:"empty,omitempty" json:"empty,omitempty"` // показывается, если в списке нет элементов

	// Правила персонализации.
	ShowIf  string `bson:"show_if,omitempty" json:"show_if,omitempty"`   // имя условия, "!" инвертирует
	BoostOn string `bson:"boost_on,omitempty" json:"boost_on,omitempty"` // "unread" | "audio_notes"
	Pinned  bool   `bson:"pinned,omitempty" json:"pinned,omitempty"`     // никогда не перемещается правилами поднятия
}

// Source описывает, откуда динамический список берёт элементы.
type Source struct {
	Type  string `bson:"type" json:"type"` // recent | unread | notes | auto | tags
	Limit int    `bson:"limit,omitempty" json:"limit,omitempty"`
}

// Button — элемент, на который можно нажать.
type Button struct {
	ID     string  `bson:"id" json:"id"`
	Text   string  `bson:"text" json:"text"`
	Action *Action `bson:"action,omitempty" json:"action,omitempty"`
	ShowIf string  `bson:"show_if,omitempty" json:"show_if,omitempty"`
}

// Типы действий.
const (
	ActionNavigate = "navigate" // перейти на другой экран
	ActionURL      = "url"      // открыть внешний URL
	ActionCallback = "callback" // выполнить именованную серверную команду (mark_read, delete, ...)
	ActionPrompt   = "prompt"   // запросить у пользователя ввод текста (поиск, заметка)
)

// Action описывает, что происходит при нажатии.
type Action struct {
	Type   string            `bson:"type" json:"type"`
	Screen string            `bson:"screen,omitempty" json:"screen,omitempty"`
	URL    string            `bson:"url,omitempty" json:"url,omitempty"`
	Name   string            `bson:"name,omitempty" json:"name,omitempty"`
	Mode   string            `bson:"mode,omitempty" json:"mode,omitempty"`
	Text   string            `bson:"text,omitempty" json:"text,omitempty"` // текст запроса
	Params map[string]string `bson:"params,omitempty" json:"params,omitempty"`
	Then   *Action           `bson:"then,omitempty" json:"then,omitempty"` // продолжение после callback
}

// ---------- Отрисованный экран (ответ REST) ----------

// RenderedScreen — то, что возвращает GET /api/v1/ui/screen/{name}: полностью разрешён,
// без шаблонов и условий. Клиентам остаётся только отрисовать его.
type RenderedScreen struct {
	Screen     string      `json:"screen"`
	Version    int         `json:"version"`
	Variant    string      `json:"variant"`
	ParseMode  string      `json:"parse_mode"`
	Components []Component `json:"components"`
	Meta       RenderMeta  `json:"meta"`
}

// RenderMeta объясняет, какие правила персонализации сработали.
type RenderMeta struct {
	TopInterest string   `json:"top_interest,omitempty"`
	Boosted     []string `json:"boosted_blocks,omitempty"`
}

// Component — разрешённый блок: "text", "button_grid" или "divider".
type Component struct {
	ID      string           `json:"id"`
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Columns int              `json:"columns,omitempty"`
	Buttons []RenderedButton `json:"buttons,omitempty"`
}

// RenderedButton — разрешённая Button.
type RenderedButton struct {
	ID     string  `json:"id"`
	Text   string  `json:"text"`
	Action *Action `json:"action,omitempty"`
}

// ---------- Реляционные сущности ----------

type User struct {
	ID         int64
	TelegramID int64
	Username   string
	FirstName  string
}

type Bookmark struct {
	ID          int64     `json:"id"`
	UserID      int64     `json:"-"`
	Kind        string    `json:"kind"` // link | note | audio
	URL         string    `json:"url,omitempty"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Content     string    `json:"content,omitempty"`
	Domain      string    `json:"domain,omitempty"`
	IsRead      bool      `json:"is_read"`
	Tags        []string  `json:"tags"`
	CreatedAt   time.Time `json:"created_at"`
}

// Stats — «история» пользователя для правил персонализации.
type Stats struct {
	Total  int
	Unread int
	Notes  int // заметки + аудио
	Links  int
}

type TagCount struct {
	Name  string
	Count int
}

// NewBookmark — входные данные CreateBookmark.
type NewBookmark struct {
	Kind, URL, Title, Description, Content, Domain string
	Tags                                           []string
}

// BookmarkFilter отбирает закладки. Пустые Kind/Query/Tag означают «без ограничения».
type BookmarkFilter struct {
	Query      string // полнотекстовый запрос
	Tag        string
	UnreadOnly bool
	Notes      bool // kind IN (note, audio)
	Limit      int
}

// Event — одна строка ui_click_events.
type Event struct {
	UserID    int64
	Screen    string
	Version   int
	Variant   string
	ButtonID  string
	EventType string // impression | click | search
	Meta      map[string]any
}
