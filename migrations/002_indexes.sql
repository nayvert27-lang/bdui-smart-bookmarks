-- 002_indexes.sql — индексы, обоснованные в docs/query_optimization.md.
-- scripts/explain_demo.sh удаляет и пересоздаёт именно их, чтобы показать планы до и после.

-- Полнотекстовый поиск (WHERE search_vector @@ websearch_to_tsquery(...)).
CREATE INDEX IF NOT EXISTS idx_bookmarks_search_gin ON bookmarks USING GIN (search_vector);

-- «Свежие закладки пользователя» — равенство + упорядоченный диапазон, узел сортировки не нужен.
CREATE INDEX IF NOT EXISTS idx_bookmarks_user_created ON bookmarks (user_id, created_at DESC);

-- Блок «Непрочитанные статьи» в главном меню — крошечный частичный индекс, только непрочитанные строки.
CREATE INDEX IF NOT EXISTS idx_bookmarks_user_unread ON bookmarks (user_id, created_at DESC) WHERE is_read = FALSE;

-- Фильтрация по тегам: PK bookmark_tags покрывает (bookmark_id, tag_id); этот индекс покрывает обратный поиск.
CREATE INDEX IF NOT EXISTS idx_bookmark_tags_tag ON bookmark_tags (tag_id, bookmark_id);

-- Аналитика (CTR по кнопкам, метрики поиска за период).
-- Покрывающий индекс: отчёт по CTR выполняется сканированием только по индексу.
CREATE INDEX IF NOT EXISTS idx_events_screen_time ON ui_click_events (screen_name, created_at DESC) INCLUDE (button_id, event_type);
CREATE INDEX IF NOT EXISTS idx_events_type_time ON ui_click_events (event_type, created_at DESC);
