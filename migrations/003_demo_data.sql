-- 003_demo_data.sql — демо-пользователь, чтобы REST API можно было изучать без Telegram.
-- Telegram id 1 — «демо»-пользователь из примеров curl в README.
INSERT INTO users (telegram_id, username, first_name) VALUES (1, 'demo', 'Demo')
ON CONFLICT (telegram_id) DO NOTHING;

WITH u AS (SELECT id FROM users WHERE telegram_id = 1),
b AS (
  INSERT INTO bookmarks (user_id, kind, url, title, description, content, domain, is_read)
  SELECT u.id, v.kind, v.url, v.title, v.description, v.content, v.domain, v.is_read
  FROM u, (VALUES
    ('link','https://go.dev/blog/go1.22','Go 1.22 is released','Range over integers and enhanced routing in net/http','', 'go.dev', FALSE),
    ('link','https://www.postgresql.org/docs/current/textsearch.html','PostgreSQL full text search','Documentation for tsvector, tsquery and GIN indexes','', 'postgresql.org', FALSE),
    ('link','https://www.mongodb.com/docs/manual/core/data-modeling-introduction/','MongoDB data modeling','Flexible document schemas and embedding vs referencing','', 'mongodb.com', TRUE),
    ('note',NULL,'Podcast ideas','Voice memo transcript about backend-driven UI','Record a podcast about backend-driven UI and server-side rendering of mobile screens','', FALSE),
    ('audio',NULL,'Standup voice note','Audio note','Remember to ship the BDUI admin API and write the migration guide','', FALSE)
  ) AS v(kind,url,title,description,content,domain,is_read)
  WHERE NOT EXISTS (SELECT 1 FROM bookmarks WHERE user_id = u.id)
  RETURNING id, title
),
t AS (
  INSERT INTO tags (user_id, name) SELECT u.id, n FROM u, unnest(ARRAY['golang','database','nosql','ideas','bdui']) AS n
  ON CONFLICT DO NOTHING RETURNING id, name
)
INSERT INTO bookmark_tags (bookmark_id, tag_id)
SELECT b.id, t.id FROM b JOIN t ON
  (b.title LIKE 'Go %' AND t.name = 'golang') OR
  (b.title LIKE 'PostgreSQL%' AND t.name = 'database') OR
  (b.title LIKE 'MongoDB%' AND t.name IN ('database','nosql')) OR
  (b.title LIKE 'Podcast%' AND t.name IN ('ideas','bdui'))
ON CONFLICT DO NOTHING;
