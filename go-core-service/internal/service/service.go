// Пакет service содержит сценарии использования, общие для REST API и клиента Telegram.
package service

import (
	"context"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bdui-core/internal/enrich"
	"bdui-core/internal/model"
	"bdui-core/internal/store"
)

type Service struct {
	Data     store.DataStore
	Enricher enrich.Enricher
}

type TGUser struct {
	ID        int64
	Username  string
	FirstName string
}

// ParseURL возвращает URL, если весь текст — один URL http(s).
func ParseURL(text string) (*url.URL, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, " \n\t") {
		return nil, false
	}
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	return u, true
}

// Save сохраняет ссылку (если текст — URL) или заметку, по возможности обогащённую заголовком и тегами.
// Сбой обогащения никогда не блокирует сохранение.
func (s *Service) Save(ctx context.Context, u TGUser, text string) (*model.Bookmark, error) {
	user, err := s.Data.UpsertUser(ctx, u.ID, u.Username, u.FirstName)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	var in model.NewBookmark
	link, isLink := ParseURL(text)
	if isLink {
		in = model.NewBookmark{Kind: "link", URL: link.String(), Domain: strings.TrimPrefix(link.Hostname(), "www."), Title: link.Hostname() + link.Path}
	} else {
		in = model.NewBookmark{Kind: "note", Content: text, Title: firstLine(text, 60)}
	}
	if s.Enricher != nil {
		ectx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		arg := text
		if isLink {
			arg = ""
		}
		res, err := s.Enricher.Enrich(ectx, in.URL, arg)
		if err != nil {
			log.Printf("enrich failed (saving without tags): %v", err)
		} else {
			if res.Title != "" && isLink {
				in.Title = res.Title
			}
			in.Description = res.Description
			if res.Domain != "" {
				in.Domain = res.Domain
			}
			in.Tags = res.Tags
			if res.Category != "" {
				in.Tags = appendUnique(in.Tags, res.Category)
			}
		}
	}
	return s.Data.CreateBookmark(ctx, user.ID, in)
}

// SaveVoice сохраняет заглушку аудиозаметки (голосовое сообщение Telegram).
func (s *Service) SaveVoice(ctx context.Context, u TGUser, seconds int, caption string) (*model.Bookmark, error) {
	user, err := s.Data.UpsertUser(ctx, u.ID, u.Username, u.FirstName)
	if err != nil {
		return nil, err
	}
	title := "Voice note (" + strconv.Itoa(seconds) + "s)"
	return s.Data.CreateBookmark(ctx, user.ID, model.NewBookmark{Kind: "audio", Title: title, Content: caption, Tags: []string{"audio"}})
}

// Callback выполняет именованную серверную команду из действия "callback" BDUI.
func (s *Service) Callback(ctx context.Context, u TGUser, name string, params map[string]string) error {
	user, err := s.Data.UpsertUser(ctx, u.ID, u.Username, u.FirstName)
	if err != nil {
		return err
	}
	id, _ := strconv.ParseInt(params["bookmark_id"], 10, 64)
	switch name {
	case "mark_read":
		return s.Data.SetRead(ctx, user.ID, id, true)
	case "mark_unread":
		return s.Data.SetRead(ctx, user.ID, id, false)
	case "delete":
		return s.Data.DeleteBookmark(ctx, user.ID, id)
	}
	return nil
}

// RecordClick сохраняет клик по кнопке для аналитики CTR.
func (s *Service) RecordClick(ctx context.Context, u TGUser, screen string, version int, variant, buttonID string) error {
	user, err := s.Data.UpsertUser(ctx, u.ID, u.Username, u.FirstName)
	if err != nil {
		return err
	}
	if variant == "" {
		variant = "default"
	}
	return s.Data.RecordEvents(ctx, []model.Event{{UserID: user.ID, Screen: screen, Version: version, Variant: variant, ButtonID: buttonID, EventType: "click"}})
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

func appendUnique(in []string, v string) []string {
	for _, x := range in {
		if x == v {
			return in
		}
	}
	return append(in, v)
}
