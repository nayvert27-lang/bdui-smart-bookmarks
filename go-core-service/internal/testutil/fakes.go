// Пакет testutil содержит реализации интерфейсов хранилищ в памяти для тестов.
package testutil

import (
	"context"
	"strings"
	"sync"
	"time"

	"bdui-core/internal/enrich"
	"bdui-core/internal/model"
	"bdui-core/internal/store"
)

type FakeScreens struct {
	Docs []*model.Screen
}

func (f *FakeScreens) PublishedVariants(_ context.Context, name string) (map[string]*model.Screen, error) {
	out := map[string]*model.Screen{}
	for _, s := range f.Docs {
		if s.Name != name || s.Status != "published" {
			continue
		}
		if cur, ok := out[s.Variant]; !ok || s.Version > cur.Version {
			out[s.Variant] = s
		}
	}
	return out, nil
}

func (f *FakeScreens) InsertIfAbsent(_ context.Context, s *model.Screen) (bool, error) {
	for _, d := range f.Docs {
		if d.Name == s.Name && d.Variant == s.Variant && d.Version == s.Version {
			return false, nil
		}
	}
	f.Docs = append(f.Docs, s)
	return true, nil
}

// FakeData — крошечный DataStore в памяти (подстрока для "search", точное совпадение тега).
type FakeData struct {
	mu        sync.Mutex
	Users     map[int64]model.User
	Bookmarks []model.Bookmark
	Events    []model.Event
	nextID    int64
}

func NewFakeData() *FakeData { return &FakeData{Users: map[int64]model.User{}} }

func (f *FakeData) UpsertUser(_ context.Context, tg int64, username, first string) (model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.Users[tg]
	if !ok {
		u = model.User{ID: tg * 10, TelegramID: tg}
	}
	if first != "" {
		u.FirstName = first
	}
	if username != "" {
		u.Username = username
	}
	f.Users[tg] = u
	return u, nil
}

func (f *FakeData) Add(userID int64, b model.Bookmark) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	b.ID, b.UserID = f.nextID, userID
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().Add(time.Duration(f.nextID) * time.Second)
	}
	f.Bookmarks = append(f.Bookmarks, b)
	return b.ID
}

func (f *FakeData) Stats(_ context.Context, userID int64) (model.Stats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var s model.Stats
	for _, b := range f.Bookmarks {
		if b.UserID != userID {
			continue
		}
		s.Total++
		if !b.IsRead {
			s.Unread++
		}
		if b.Kind == "link" {
			s.Links++
		} else {
			s.Notes++
		}
	}
	return s, nil
}

func (f *FakeData) ListBookmarks(_ context.Context, userID int64, fl model.BookmarkFilter) ([]model.Bookmark, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Bookmark
	for i := len(f.Bookmarks) - 1; i >= 0; i-- { // сначала новые
		b := f.Bookmarks[i]
		if b.UserID != userID || (fl.UnreadOnly && b.IsRead) || (fl.Notes && b.Kind == "link") {
			continue
		}
		if fl.Query != "" && !strings.Contains(strings.ToLower(b.Title+" "+b.Description+" "+b.Content), strings.ToLower(fl.Query)) {
			continue
		}
		if fl.Tag != "" && !contains(b.Tags, fl.Tag) {
			continue
		}
		out = append(out, b)
		if fl.Limit > 0 && len(out) >= fl.Limit {
			break
		}
	}
	return out, nil
}

func (f *FakeData) GetBookmark(_ context.Context, userID, id int64) (*model.Bookmark, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.Bookmarks {
		if b.ID == id && b.UserID == userID {
			cp := b
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *FakeData) CreateBookmark(ctx context.Context, userID int64, in model.NewBookmark) (*model.Bookmark, error) {
	id := f.Add(userID, model.Bookmark{Kind: in.Kind, URL: in.URL, Title: in.Title, Description: in.Description, Content: in.Content, Domain: in.Domain, Tags: in.Tags})
	return f.GetBookmark(ctx, userID, id)
}

func (f *FakeData) SetRead(_ context.Context, userID, id int64, read bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.Bookmarks {
		if f.Bookmarks[i].ID == id && f.Bookmarks[i].UserID == userID {
			f.Bookmarks[i].IsRead = read
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *FakeData) DeleteBookmark(_ context.Context, userID, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.Bookmarks {
		if f.Bookmarks[i].ID == id && f.Bookmarks[i].UserID == userID {
			f.Bookmarks = append(f.Bookmarks[:i], f.Bookmarks[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *FakeData) ListTags(_ context.Context, userID int64, limit int) ([]model.TagCount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	counts := map[string]int{}
	var order []string
	for _, b := range f.Bookmarks {
		if b.UserID != userID {
			continue
		}
		for _, t := range b.Tags {
			if counts[t] == 0 {
				order = append(order, t)
			}
			counts[t]++
		}
	}
	var out []model.TagCount
	for _, t := range order {
		out = append(out, model.TagCount{Name: t, Count: counts[t]})
	}
	return out, nil
}

func (f *FakeData) RecordEvents(_ context.Context, evs []model.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Events = append(f.Events, evs...)
	return nil
}

func (f *FakeData) EventsOfType(t string) []model.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Event
	for _, e := range f.Events {
		if e.EventType == t {
			out = append(out, e)
		}
	}
	return out
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// FakeEnricher возвращает заготовленный результат (или ошибку).
type FakeEnricher struct {
	Res   *enrich.Result
	Err   error
	Calls int
}

func (f *FakeEnricher) Enrich(_ context.Context, _, _ string) (*enrich.Result, error) {
	f.Calls++
	return f.Res, f.Err
}
