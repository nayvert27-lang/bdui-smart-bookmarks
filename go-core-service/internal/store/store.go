// Пакет store определяет интерфейсы хранения и их реализации для MongoDB и PostgreSQL.
package store

import (
	"context"
	"errors"

	"bdui-core/internal/model"
)

var ErrNotFound = errors.New("not found")

// ScreenStore — сторона MongoDB: версионируемые документы экранов BDUI.
type ScreenStore interface {
	// PublishedVariants возвращает максимальную опубликованную версию каждого варианта экрана,
	// с ключом по имени варианта. Пустая карта (без ошибки) означает, что экрана не существует.
	PublishedVariants(ctx context.Context, name string) (map[string]*model.Screen, error)
	// InsertIfAbsent вставляет экран, только если (name, variant, version) ещё нет.
	InsertIfAbsent(ctx context.Context, s *model.Screen) (bool, error)
}

// DataStore — сторона PostgreSQL: пользователи, закладки, теги, аналитика.
type DataStore interface {
	UpsertUser(ctx context.Context, telegramID int64, username, firstName string) (model.User, error)
	Stats(ctx context.Context, userID int64) (model.Stats, error)
	ListBookmarks(ctx context.Context, userID int64, f model.BookmarkFilter) ([]model.Bookmark, error)
	GetBookmark(ctx context.Context, userID, id int64) (*model.Bookmark, error)
	CreateBookmark(ctx context.Context, userID int64, in model.NewBookmark) (*model.Bookmark, error)
	SetRead(ctx context.Context, userID, id int64, read bool) error
	DeleteBookmark(ctx context.Context, userID, id int64) error
	ListTags(ctx context.Context, userID int64, limit int) ([]model.TagCount, error)
	RecordEvents(ctx context.Context, events []model.Event) error
}
