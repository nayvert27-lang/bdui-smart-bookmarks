# Architecture

```mermaid
flowchart LR
  TG[Telegram user] <--> BOT
  subgraph GO["go-core-service (Go, Gin)"]
    BOT[Telegram client<br/>thin BDUI renderer]
    API[BDUI delivery API<br/>GET /api/v1/ui/screen/&#123;name&#125;]
    R[Renderer<br/>templates · rules · variants]
    BOT -- HTTP JSON --> API --> R
  end
  subgraph PY["python-admin-service (FastAPI)"]
    ADM[Screen CRUD + versioning + validation]
    ENR[Content enrichment<br/>TF-IDF / optional LLM]
    ANA[Analytics<br/>CTR, A/B, search]
  end
  MG[(MongoDB<br/>ui_screens<br/>content_metadata)]
  PG[(PostgreSQL<br/>users bookmarks tags<br/>bookmark_tags ui_click_events)]
  R -- read published screens --> MG
  R -- user data, stats --> PG
  R -- impressions / search events --> PG
  BOT -- clicks --> PG
  ADM -- write versions --> MG
  ENR -- metadata --> MG
  BOT -- save link/note --> ENR
  ANA -- read --> PG
  Admin[Admin / curl / Swagger] --> ADM
```

## Responsibilities

| Service | Owns | Never does |
|---|---|---|
| `go-core-service` | rendering screens, user personalisation, bookmark CRUD, Telegram I/O, writing analytics events | editing screen documents (except seeding missing defaults) |
| `python-admin-service` | screen lifecycle (create / validate / version / publish / rollback), enrichment, reporting | rendering or talking to Telegram |

The only coupling is the **screen JSON contract**: `python-admin-service/app/schemas.py` (strict validation, `extra=forbid`) and
`go-core-service/internal/model/model.go`. A pytest contract test validates the Go seed screens against the Python schema, so drift fails CI.

## Request flow: `/menu`

1. Bot calls `GET /api/v1/ui/screen/main_menu?user_id=…` on the Go API (the bot is a real HTTP client of its own API).
2. Renderer loads the highest **published** version of each variant from MongoDB, picks a variant (see below).
3. It upserts the user, loads `stats` (total / unread / notes) from PostgreSQL.
4. User rule: dominant interest = `audio_notes` if notes > unread, `unread` if there are unread items, else none.
   Blocks with `boost_on == interest` move directly below the last `pinned` block.
5. Blocks are resolved: `show_if` conditions, `{{templates}}` (values HTML-escaped), dynamic lists (`bookmark_list`, `tag_list`) are expanded from PostgreSQL.
6. Response = flat `components` (`text`, `button_grid`, `divider`) with fully resolved actions. Impression events (and a `search` event with result count + latency) are written to `ui_click_events`.
7. The bot draws text + inline keyboard. `callback_data` is a short token (Telegram allows 64 bytes) mapped in memory to the action; a tap records a `click` and executes the action (`navigate` → fetch next screen and edit the message, `callback` → mark_read/mark_unread/delete, `prompt` → expect next text as search/note).

## BDUI screen document (MongoDB `ui_screens`)

```jsonc
{ "name": "main_menu", "variant": "default", "version": 3, "status": "published",   // draft | published
  "description": "...", "created_by": "admin", "created_at": ISODate, "updated_at": ISODate,
  "layout": { "parse_mode": "HTML", "blocks": [
    { "id": "header", "type": "text", "pinned": true, "text": "Hi {{user.first_name}}" },
    { "id": "unread_block", "type": "group", "show_if": "has_unread", "boost_on": "unread",
      "children": [ { "id": "unread_list", "type": "bookmark_list", "source": {"type":"unread","limit":3} } ] },
    { "id": "actions", "type": "button_grid", "columns": 2, "buttons": [
        { "id": "btn_search", "text": "🔎 Search", "action": {"type":"prompt","mode":"search","text":"Keywords?"} } ] } ] } }
```

* Block types: `text`, `button_grid`, `bookmark_list`, `tag_list`, `group` (nesting → widget tree), `divider`.
* Actions: `navigate {screen, params}`, `url {url}`, `callback {name, params, then}`, `prompt {mode, text}`.
* Conditions (`show_if`, `!` negates): `has_bookmarks no_bookmarks has_unread has_notes has_query has_tag bookmark_unread bookmark_read bookmark_has_url`.
  Unknown condition names evaluate to **false** in Go (fail closed) and are rejected by the admin API.
* Template variables: `user.*`, `stats.*`, `query`, `tag`, `param.*`, `bookmark.*` (card screen), `item.*` (inside lists).
* **Versioning**: unique index `(name, variant, version)`. `PUT` never mutates — it inserts `version+1`. The served version is *max(version) where status = published*, so drafts are invisible until `/publish`, and rollback is “re-insert an old version as a new one”.
* **A/B variants**: users are bucketed deterministically (`telegram_id mod #variants`) over `default` + every published variant. `?variant=B` forces one. `/api/v1/analytics/ab` compares CTR per variant.
* Seeding is *insert-if-absent* keyed on `(name, variant, version)`, so restarts never overwrite admin edits.

## Analytics event model (`ui_click_events`)

| `event_type` | written by | meaning |
|---|---|---|
| `impression` | Go renderer, per rendered button | denominator of CTR |
| `click` | Telegram client / `POST /ui/events` | numerator of CTR |
| `search` | Go renderer when `q` is set | `meta = {query, results, latency_ms}` for search metrics |

Dynamic list items share one `button_id` (`<block_id>_item`) so CTR aggregates per widget instead of per bookmark.
Limitation: Telegram URL buttons open directly and do not call back, so `🔗 Open` has impressions but no clicks.

## Security notes

* `/content/enrich` fetches arbitrary URLs → SSRF guard (http/https only, DNS-resolved IPs must be public, each redirect hop re-checked, 1 MB cap, 6 s timeout). `ENRICH_ALLOW_PRIVATE=1` disables it for local dev only.
* All SQL is parameterised (the Go list query builds placeholders only, never values).
* The admin API has **no authentication** — put it behind a gateway / VPN or add an API-key dependency before exposing it.
* Values substituted into message text are HTML-escaped; admin-authored markup is trusted.
