\set u 42
\echo '=== Q1 full-text search (one user)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id, title FROM bookmarks
 WHERE user_id = :u AND search_vector @@ websearch_to_tsquery('english', 'postgres index')
 ORDER BY ts_rank(search_vector, websearch_to_tsquery('english', 'postgres index')) DESC LIMIT 10;
\echo '=== Q1b full-text search (global, rare term)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id FROM bookmarks WHERE search_vector @@ websearch_to_tsquery('english', 'quantum') LIMIT 20;
\echo '=== Q2 recent bookmarks of a user'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id, title FROM bookmarks WHERE user_id = :u ORDER BY created_at DESC LIMIT 5;
\echo '=== Q3 unread block'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id, title FROM bookmarks WHERE user_id = :u AND is_read = FALSE ORDER BY created_at DESC LIMIT 3;
\echo '=== Q4 tag filter'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT b.id FROM bookmarks b JOIN bookmark_tags bt ON bt.bookmark_id = b.id WHERE bt.tag_id = 7 ORDER BY b.created_at DESC LIMIT 10;
\echo '=== Q5 CTR report (last hour, one screen)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT button_id, count(*) FILTER (WHERE event_type='impression') i, count(*) FILTER (WHERE event_type='click') c
 FROM ui_click_events WHERE screen_name='main_menu' AND created_at >= now() - interval '1 hour' GROUP BY button_id;
