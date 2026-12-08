package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"bdui-core/internal/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Close() { p.pool.Close() }

func (p *Postgres) UpsertUser(ctx context.Context, tg int64, username, first string) (model.User, error) {
	u := model.User{TelegramID: tg}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO users (telegram_id, username, first_name) VALUES ($1, NULLIF($2,''), $3)
		ON CONFLICT (telegram_id) DO UPDATE SET
			username   = COALESCE(NULLIF(EXCLUDED.username,''), users.username),
			first_name = CASE WHEN EXCLUDED.first_name <> '' THEN EXCLUDED.first_name ELSE users.first_name END
		RETURNING id, COALESCE(username,''), first_name`, tg, username, first).
		Scan(&u.ID, &u.Username, &u.FirstName)
	return u, err
}

func (p *Postgres) Stats(ctx context.Context, userID int64) (model.Stats, error) {
	var s model.Stats
	err := p.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE NOT is_read),
		       count(*) FILTER (WHERE kind IN ('note','audio')),
		       count(*) FILTER (WHERE kind = 'link')
		FROM bookmarks WHERE user_id = $1`, userID).Scan(&s.Total, &s.Unread, &s.Notes, &s.Links)
	return s, err
}

const bookmarkCols = `b.id, b.user_id, b.kind, COALESCE(b.url,''), b.title, b.description, b.content, b.domain, b.is_read, b.created_at,
	COALESCE((SELECT array_agg(t.name ORDER BY t.name) FROM bookmark_tags bt JOIN tags t ON t.id = bt.tag_id WHERE bt.bookmark_id = b.id), '{}')`

func scanBookmark(r pgx.Row) (*model.Bookmark, error) {
	var b model.Bookmark
	err := r.Scan(&b.ID, &b.UserID, &b.Kind, &b.URL, &b.Title, &b.Description, &b.Content, &b.Domain, &b.IsRead, &b.CreatedAt, &b.Tags)
	return &b, err
}

func (p *Postgres) ListBookmarks(ctx context.Context, userID int64, f model.BookmarkFilter) ([]model.Bookmark, error) {
	if f.Limit <= 0 || f.Limit > 50 {
		f.Limit = 10
	}
	where := []string{"b.user_id = $1"}
	args := []any{userID}
	order := "b.created_at DESC"
	if f.Query != "" {
		args = append(args, f.Query)
		where = append(where, "b.search_vector @@ websearch_to_tsquery('english', $"+itoa(len(args))+")")
		order = "ts_rank(b.search_vector, websearch_to_tsquery('english', $" + itoa(len(args)) + ")) DESC, b.created_at DESC"
	}
	if f.Tag != "" {
		args = append(args, f.Tag)
		where = append(where, `EXISTS (SELECT 1 FROM bookmark_tags bt JOIN tags t ON t.id = bt.tag_id
			WHERE bt.bookmark_id = b.id AND t.user_id = b.user_id AND t.name = $`+itoa(len(args))+`)`)
	}
	if f.UnreadOnly {
		where = append(where, "b.is_read = FALSE")
	}
	if f.Notes {
		where = append(where, "b.kind IN ('note','audio')")
	}
	args = append(args, f.Limit)
	q := "SELECT " + bookmarkCols + " FROM bookmarks b WHERE " + strings.Join(where, " AND ") +
		" ORDER BY " + order + " LIMIT $" + itoa(len(args))
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Bookmark
	for rows.Next() {
		b, err := scanBookmark(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (p *Postgres) GetBookmark(ctx context.Context, userID, id int64) (*model.Bookmark, error) {
	b, err := scanBookmark(p.pool.QueryRow(ctx,
		"SELECT "+bookmarkCols+" FROM bookmarks b WHERE b.id = $1 AND b.user_id = $2", id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func (p *Postgres) CreateBookmark(ctx context.Context, userID int64, in model.NewBookmark) (*model.Bookmark, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO bookmarks (user_id, kind, url, title, description, content, domain)
		VALUES ($1, $2, NULLIF($3,''), $4, $5, $6, $7) RETURNING id`,
		userID, in.Kind, in.URL, in.Title, in.Description, in.Content, in.Domain).Scan(&id)
	if err != nil {
		return nil, err
	}
	for _, name := range in.Tags {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		var tagID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO tags (user_id, name) VALUES ($1, $2)
			ON CONFLICT (user_id, name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, userID, name).Scan(&tagID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bookmark_tags (bookmark_id, tag_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, tagID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return p.GetBookmark(ctx, userID, id)
}

func (p *Postgres) SetRead(ctx context.Context, userID, id int64, read bool) error {
	ct, err := p.pool.Exec(ctx, `UPDATE bookmarks SET is_read = $3 WHERE id = $1 AND user_id = $2`, id, userID, read)
	if err == nil && ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) DeleteBookmark(ctx context.Context, userID, id int64) error {
	ct, err := p.pool.Exec(ctx, `DELETE FROM bookmarks WHERE id = $1 AND user_id = $2`, id, userID)
	if err == nil && ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) ListTags(ctx context.Context, userID int64, limit int) ([]model.TagCount, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `
		SELECT t.name, count(bt.bookmark_id) AS n FROM tags t
		JOIN bookmark_tags bt ON bt.tag_id = t.id
		WHERE t.user_id = $1 GROUP BY t.name ORDER BY n DESC, t.name LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.TagCount
	for rows.Next() {
		var tc model.TagCount
		if err := rows.Scan(&tc.Name, &tc.Count); err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

func (p *Postgres) RecordEvents(ctx context.Context, evs []model.Event) error {
	if len(evs) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, e := range evs {
		meta, _ := json.Marshal(e.Meta)
		if e.Meta == nil {
			meta = []byte("{}")
		}
		b.Queue(`INSERT INTO ui_click_events (user_id, screen_name, screen_version, variant, button_id, event_type, meta)
			VALUES (NULLIF($1,0), $2, $3, $4, $5, $6, $7)`,
			e.UserID, e.Screen, e.Version, e.Variant, e.ButtonID, e.EventType, meta)
	}
	br := p.pool.SendBatch(ctx, b)
	defer br.Close()
	for range evs {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}
