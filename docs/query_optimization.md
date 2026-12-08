# Query optimisation: `EXPLAIN ANALYZE` before / after

Everything here is **measured, not illustrative**: `./scripts/explain_demo.sh` (also `make explain`) creates a throw-away
`bench` database inside the compose Postgres, loads **500 000 bookmarks / 1 000 users / 500 000 UI events** with
synthetic text, runs [`scripts/bench_queries.sql`](../scripts/bench_queries.sql) with only primary keys / unique constraints
("before"), applies [`migrations/002_indexes.sql`](../migrations/002_indexes.sql), runs it again ("after"), and writes the
complete plans to [`explain_output.txt`](explain_output.txt). Numbers below are from one run on a laptop (Postgres 16, Docker/OrbStack,
warm-ish cache); absolute values vary, the plan shapes do not.

| # | Query (used by…) | Before | After | Plan change |
|---|---|---|---|---|
| Q1b | full-text search, selective term (`search_results`, `q=`) | **55.7 ms** | **0.022 ms** | Seq Scan, 499 990 rows filtered → Bitmap Index Scan on `idx_bookmarks_search_gin` |
| Q2 | recent bookmarks of a user (`main_menu` “Recently saved”) | **17.0 ms** | **0.028 ms** | Parallel Seq Scan + top-N sort → Index Scan on `(user_id, created_at DESC)`, no sort node |
| Q3 | unread block (`main_menu` “Unread articles”) | **22.5 ms** | **0.023 ms** | Parallel Seq Scan + sort → Index Scan on partial index `WHERE is_read = FALSE` |
| Q4 | tag filter (`tag_filter` → `search_results?tag=`) | **7.8 ms** | **0.36 ms** | Seq Scan on `bookmark_tags` (166 666 rows filtered) → Bitmap Index Scan on `(tag_id, bookmark_id)` |
| Q5 | CTR report, one screen, last hour (Python analytics) | **13.6 ms** | **0.93 ms** | Parallel Seq Scan + sort → Bitmap scan on covering index `(screen_name, created_at DESC) INCLUDE (button_id, event_type)` |
| Q1 | full-text search, *common* words, one user | **29.4 ms** | **14.4 ms** | see “Honest caveat” below |

## Q2 — the “recent bookmarks” query, in full

```sql
SELECT id, title FROM bookmarks WHERE user_id = 42 ORDER BY created_at DESC LIMIT 5;
```

Before (no index): every row of the table is read and discarded unless `user_id = 42`.

```
 Limit (actual rows=5 loops=1)
   ->  Gather Merge (actual rows=5 loops=1)
         ->  Sort (actual rows=5 loops=3)
               Sort Key: created_at DESC
               Sort Method: top-N heapsort  Memory: 25kB
               ->  Parallel Seq Scan on bookmarks (actual rows=167 loops=3)
                     Filter: (user_id = 42)
                     Rows Removed by Filter: 166500
                     Buffers: shared hit=7762 read=17182
 Execution Time: 16.998 ms
```

After `CREATE INDEX idx_bookmarks_user_created ON bookmarks (user_id, created_at DESC)`:

```
 Limit (actual rows=5 loops=1)
   ->  Index Scan using idx_bookmarks_user_created on bookmarks (actual rows=5 loops=1)
         Index Cond: (user_id = 42)
         Buffers: shared hit=4 read=4
 Execution Time: 0.028 ms
```

**Why it works:** the equality column comes first and the sort column second, so rows for one user are already stored in
`created_at DESC` order inside the index. Postgres stops after 5 entries — 8 buffers instead of ~25 000 — and the Sort node disappears.

## Q1b — full-text search with a GIN index

```sql
SELECT id FROM bookmarks WHERE search_vector @@ websearch_to_tsquery('english', 'quantum') LIMIT 20;
```

Before: `Seq Scan … Filter: (search_vector @@ '''quantum'''::tsquery) Rows Removed by Filter: 499990` → 55.7 ms, 24 944 buffers.
After: `Bitmap Index Scan on idx_bookmarks_search_gin` → 0.022 ms, 3 buffers.

`search_vector` is a **generated stored column** (`title` weight A, `description` B, `content` C), so there is no trigger to
maintain and no per-query `to_tsvector()` call (which could not use an index anyway).

## Q3 — partial index for the “unread” block

`CREATE INDEX idx_bookmarks_user_unread ON bookmarks (user_id, created_at DESC) WHERE is_read = FALSE`
only contains unread rows, so it stays small as users read their backlog, and the personalisation rule that shows
“📖 Unread articles” first is cheap for every menu render.

## Q5 — analytics: covering index

The CTR report touches only `screen_name`, `created_at`, `button_id`, `event_type`. The `INCLUDE` columns make the index
*covering*; after enough `VACUUM`s the planner can use an index-only scan. In this run it chose a Bitmap Heap Scan (the
visibility map of a freshly loaded table is not set yet) — still 14× faster. `ui_click_events` is append-only and grows fastest,
so for real production volumes also consider monthly range partitioning on `created_at`.

## Honest caveat (Q1)

In the benchmark every document is drawn from the same 20-word vocabulary, so `'postgres index'` matches **30 % of all rows**
(`idx_bookmarks_search_gin` returns 152 253 candidate rows). The plan becomes `BitmapAnd(user_id index, GIN index)`; it is still
2× faster, but a GIN index cannot help much when a query is *not selective*. Real text is far more skewed (the selective Q1b
shape), and the per-user restriction in the app keeps result sets small. If you need to rank huge result sets, add
`pg_trgm`/`RUM` or push ranking into a dedicated search engine.

## Index inventory and write cost

| Index | Serves |
|---|---|
| `idx_bookmarks_search_gin` | `search_vector @@ …` |
| `idx_bookmarks_user_created` | recent list, `search_results` without filter |
| `idx_bookmarks_user_unread` (partial) | unread block / `filter=unread` |
| `idx_bookmark_tags_tag` | tag → bookmarks (the PK already covers bookmark → tags) |
| `idx_events_screen_time` (covering) | CTR / A-B reports |
| `idx_events_type_time` | search metrics (`event_type = 'search'`) |

Every index slows `INSERT`s a little; GIN is the most expensive (use `fastupdate`, the default, for bursty writes).
Bookmarks are written rarely and read on every menu render, so the trade-off is clearly favourable. Unused indexes can be found with
`SELECT relname, idx_scan FROM pg_stat_user_indexes ORDER BY idx_scan;`.

## Reproduce

```bash
make up            # or: docker compose up -d postgres
make explain       # ./scripts/explain_demo.sh 500000  -> docs/explain_output.txt
```
