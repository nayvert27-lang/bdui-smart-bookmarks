-- 001_schema.sql — реляционное ядро Smart Bookmarks.
-- Монтируется в postgres:/docker-entrypoint-initdb.d, поэтому выполняется один раз при первом запуске.

CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,
    telegram_id   BIGINT       NOT NULL UNIQUE,
    username      TEXT,
    first_name    TEXT         NOT NULL DEFAULT '',
    language_code TEXT         NOT NULL DEFAULT 'en',
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS bookmarks (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind        TEXT        NOT NULL DEFAULT 'link' CHECK (kind IN ('link', 'note', 'audio')),
    url         TEXT,
    title       TEXT        NOT NULL DEFAULT '',
    description TEXT        NOT NULL DEFAULT '',
    content     TEXT        NOT NULL DEFAULT '',   -- тело заметки / извлечённый текст
    domain      TEXT        NOT NULL DEFAULT '',
    is_read     BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Взвешенный полнотекстовый документ: заголовок (A) > описание (B) > содержимое (C).
    search_vector tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(title, '')),       'A') ||
        setweight(to_tsvector('english', coalesce(description, '')), 'B') ||
        setweight(to_tsvector('english', coalesce(content, '')),     'C')
    ) STORED
);

CREATE TABLE IF NOT EXISTS tags (
    id      BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name    TEXT   NOT NULL,
    UNIQUE (user_id, name)
);

CREATE TABLE IF NOT EXISTS bookmark_tags (
    bookmark_id BIGINT NOT NULL REFERENCES bookmarks(id) ON DELETE CASCADE,
    tag_id      BIGINT NOT NULL REFERENCES tags(id)      ON DELETE CASCADE,
    PRIMARY KEY (bookmark_id, tag_id)
);

-- Аналитика BDUI: одна строка на показ, клик или поиск.
CREATE TABLE IF NOT EXISTS ui_click_events (
    id             BIGSERIAL PRIMARY KEY,
    user_id        BIGINT      REFERENCES users(id) ON DELETE SET NULL,
    screen_name    TEXT        NOT NULL,
    screen_version INT         NOT NULL DEFAULT 0,
    variant        TEXT        NOT NULL DEFAULT 'default',
    button_id      TEXT        NOT NULL DEFAULT '',
    event_type     TEXT        NOT NULL DEFAULT 'click' CHECK (event_type IN ('impression', 'click', 'search')),
    meta           JSONB       NOT NULL DEFAULT '{}'::jsonb,   -- поиск: {query, results, latency_ms}
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
