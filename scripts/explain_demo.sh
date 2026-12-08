#!/usr/bin/env bash
# Воспроизводит docs/query_optimization.md на одноразовой базе `bench` внутри Postgres из compose.
# Нужен `docker compose up -d postgres`. Использование: ./scripts/explain_demo.sh [строк]   (по умолчанию 500000)
set -euo pipefail
cd "$(dirname "$0")/.."
ROWS=${1:-500000}
PSQL() { docker compose exec -T postgres sh -c "psql -v ON_ERROR_STOP=1 -q -U \$POSTGRES_USER -d ${1}" ; }
OUT=docs/explain_output.txt

docker compose exec -T postgres sh -c 'psql -q -U $POSTGRES_USER -d postgres -c "DROP DATABASE IF EXISTS bench" -c "CREATE DATABASE bench"'
PSQL bench < migrations/001_schema.sql

PSQL bench <<SQL
INSERT INTO users (telegram_id, first_name) SELECT g, 'u' || g FROM generate_series(1, 1000) g;
WITH words AS (SELECT ARRAY['postgres','index','golang','docker','kubernetes','recipe','travel','python','mongodb','design','finance','health','science','news','video','audio','cache','search','backend','tutorial','quantum'] w)
INSERT INTO bookmarks (user_id, kind, url, title, description, content, domain, is_read, created_at)
SELECT 1 + (g % 1000), CASE WHEN g % 10 = 0 THEN 'note' ELSE 'link' END, 'https://example.com/' || g,
       (SELECT string_agg(w[1 + (hashtext(g || '-t-' || k) & 2147483647) % 20], ' ') FROM words, generate_series(1, 4) k),
       (SELECT string_agg(w[1 + (hashtext(g || '-d-' || k) & 2147483647) % 20], ' ') FROM words, generate_series(1, 12) k),
       '', 'example.com', random() < 0.7, now() - (g || ' seconds')::interval
FROM generate_series(1, $ROWS) g;
UPDATE bookmarks SET title = title || ' quantum' WHERE id % 50000 = 0;   -- один редкий термин
INSERT INTO tags (user_id, name) SELECT 1 + (g % 1000), 'tag' || g FROM generate_series(1, 5000) g;
INSERT INTO bookmark_tags SELECT b.id, 1 + (b.id % 5000) FROM bookmarks b WHERE b.id % 3 = 0 ON CONFLICT DO NOTHING;
INSERT INTO ui_click_events (user_id, screen_name, button_id, event_type, created_at)
SELECT 1 + (g % 1000), (ARRAY['main_menu','search_results','bookmark_card'])[1 + g % 3], 'btn_' || (g % 8),
       CASE WHEN g % 6 = 0 THEN 'click' ELSE 'impression' END, now() - (g % 200000 || ' seconds')::interval
FROM generate_series(1, $ROWS) g;
ANALYZE;
SQL

{
  echo "##### BEFORE: tables + primary keys only (no 002_indexes.sql) — $ROWS bookmarks"
  PSQL bench < scripts/bench_queries.sql
  PSQL bench < migrations/002_indexes.sql
  PSQL bench <<< "ANALYZE;"
  echo; echo "##### AFTER: with migrations/002_indexes.sql"
  PSQL bench < scripts/bench_queries.sql
} 2>&1 | tee "$OUT"
docker compose exec -T postgres sh -c 'psql -q -U $POSTGRES_USER -d postgres -c "DROP DATABASE bench"'
echo "wrote $OUT"
