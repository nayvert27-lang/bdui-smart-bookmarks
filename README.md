[Русский](#ru) | [English](#en)

<a id="ru"></a>

# BDUI Smart Bookmarks

Сервис **Backend-Driven UI (BDUI)** и Telegram-бот «Умные сохранённые сообщения». В боте **нет захардкоженных меню**: каждое сообщение
и inline-клавиатура рисуются из JSON-экранов, которые хранятся в MongoDB, персонализируются для пользователя данными из PostgreSQL и
редактируются «на лету» через админский API на FastAPI — **без передеплоя и перезапуска**.

| | |
|---|---|
| **go-core-service** | Go + Gin. API доставки BDUI, движок правил, API закладок, Telegram-клиент (`go-telegram-bot-api`). |
| **python-admin-service** | Python + FastAPI. CRUD экранов, валидация, версионирование, откат; обогащение контента (TF-IDF, опционально LLM); аналитика CTR и поиска. Swagger на `/docs`. |
| **PostgreSQL 16** | `users`, `bookmarks` (сгенерированный `tsvector` + GIN), `tags`, `bookmark_tags`, `ui_click_events`. |
| **MongoDB 7** | `ui_screens` (версионируемые документы экранов), `content_metadata` (разобранные метаданные ссылок). |

## Архитектура

```text
                    ┌──────────────┐
   Пользователь ◄───►  Telegram-бот │   (тонкий клиент: текст + inline-клавиатура из JSON)
                    └──────┬───────┘
                           │ HTTP  GET /api/v1/ui/screen/{name}?user_id=…
                 ┌─────────▼──────────────────────────────┐        POST /content/enrich
                 │ go-core-service :8080                   │───────────────────────────────┐
                 │  Рендерер: шаблоны · show_if · правила   │                               │
                 │  пользователя (boost) · A/B · списки     │                               │
                 └───────┬───────────────────┬─────────────┘                               │
      опубликованные экраны                  │ данные пользователя, статистика,            │
                         │                   │ показы / клики / поисковые запросы          │
                 ┌───────▼───────┐   ┌───────▼────────┐                          ┌─────────▼────────────┐
                 │   MongoDB     │   │  PostgreSQL    │◄─────── чтение ──────────│ python-admin :8000   │
                 │ ui_screens    │◄──┼────────────────┼──── запись версий ───────│ CRUD/версии экранов  │
                 │ content_meta- │◄──┼────────────────┼──── запись метаданных ───│ обогащение · аналитика│
                 │ data          │   │                │                          └──────────▲───────────┘
                 └───────────────┘   └────────────────┘                                     │
                                                                          curl / Swagger / CI (админ)
```

Та же схема в Mermaid, поток запроса, схема документа и заметки по безопасности: [docs/architecture.md](docs/architecture.md).

### Зачем нужны и PostgreSQL, и MongoDB?

| Данные | Форма | Хранилище | Причина |
|---|---|---|---|
| пользователи, закладки, теги, связь закладка↔тег, события кликов | фиксированная схема, связи, агрегаты | **PostgreSQL** | Внешние ключи и `UNIQUE (user_id, name)` защищают целостность; фильтрация по тегам «многие-ко-многим» — это join; полнотекстовый поиск (`tsvector` + GIN, ранжирование) и отчёты CTR/A-B (`GROUP BY … FILTER`, `percentile_cont`) — сильная сторона SQL. |
| BDUI-экраны | глубоко вложенные разнородные деревья виджетов, меняющиеся каждый спринт | **MongoDB** | Экран — один самодостаточный документ, читается одним запросом; новый блок/поле не требует **миграции**; версии и варианты — просто новые документы. |
| результат обогащения | разные поля для разных страниц (OpenGraph, ключевые слова, язык…) | **MongoDB** | Метаданные без жёсткой схемы, upsert по URL, а также корпус для IDF. |

Каждая база делает то, что у неё получается лучше всего; контракт между ними — только идентификаторы и имена (`screen_name`, `button_id`), а изменение UI никогда не затрагивает реляционную схему.

## Быстрый старт

Требования: Docker (compose v2). Для тестов без Docker: Go ≥ 1.25 и Python ≥ 3.9.

```bash
git clone … && cd bdui-smart-bookmarks
make up            # копирует .env.example → .env, собирает и запускает postgres, mongo, go-core, python-admin
```

* Go API: <http://localhost:8080/api/v1/ui/screen/main_menu?user_id=1>
* Swagger / OpenAPI: <http://localhost:8000/docs> (сырой: `/openapi.json`)
* Экраны по умолчанию (`main_menu`, `bookmark_card`, `search_results`, `tag_filter`) **загружаются в MongoDB при старте Go-сервиса**; в Postgres демо-пользователь (`telegram_id = 1`) создаётся из `migrations/003_demo_data.sql`. `make seed` повторяет оба шага идемпотентно.
* **Telegram-бот:** создайте бота у @BotFather, впишите токен в `.env` (`TELEGRAM_BOT_TOKEN=…`), снова выполните `make up` и отправьте `/start`. Без токена работает только REST API — этого достаточно для всего, что описано ниже.
* Конфликт портов? Измените `POSTGRES_PORT`, `MONGO_PORT`, `GO_CORE_PORT`, `PYTHON_ADMIN_PORT` в `.env`.

### Цели Make

| | |
|---|---|
| `make up` / `down` / `logs` | запуск стека |
| `make test` | `go test ./... -race` **и** `pytest` (базы данных не нужны: фейки + mongomock) |
| `make seed` | (пере)загрузить экраны по умолчанию + демо-пользователя |
| `make explain` | пересобрать бенчмарк `EXPLAIN ANALYZE` до/после ([docs/query_optimization.md](docs/query_optimization.md)) |

## Как изменение BDUI доходит до бота без перезапуска

```bash
# 1. Что сегодня получает демо-пользователь (Telegram id 1)? Обратите внимание на "version": 1 и закреплённый заголовок.
curl -s 'localhost:8080/api/v1/ui/screen/main_menu?user_id=1&first_name=Demo' | jq '{version, meta, header: .components[0].text}'

# 2. Публикуем версию 2 экрана main_menu через админский API (новый заголовок, ещё одна кнопка).
curl -s -X PUT localhost:8000/api/v1/admin/screens/main_menu -H 'content-type: application/json' -d '{
  "description": "spring campaign",
  "layout": { "parse_mode": "HTML", "blocks": [
    {"id":"header","type":"text","pinned":true,
     "text":"🌸 <b>Spring sale of ideas</b>\nHi {{user.first_name}}, {{stats.unread}} unread items waiting."},
    {"id":"recent_list","type":"bookmark_list","show_if":"has_bookmarks","text":"<b>🕘 Latest</b>",
     "source":{"type":"recent","limit":3}},
    {"id":"actions","type":"button_grid","columns":2,"buttons":[
      {"id":"btn_search","text":"🔎 Find","action":{"type":"prompt","mode":"search","text":"Keywords?"}},
      {"id":"btn_tags","text":"🏷 Topics","action":{"type":"navigate","screen":"tag_filter"}},
      {"id":"btn_new","text":"✨ NEW: unread","action":{"type":"navigate","screen":"search_results","params":{"filter":"unread"}}}]}]}}' | jq '{name,version,status}'

# 3. Тот же запрос, что в шаге 1, — теперь Go-сервис отдаёт версию 2. Отправьте боту /menu: новый заголовок и новые кнопки.
curl -s 'localhost:8080/api/v1/ui/screen/main_menu?user_id=1&first_name=Demo' | jq '{version, header: .components[0].text}'

# 4. Что-то пошло не так? Откат (создаётся версия 3 — копия версии 1). Ничего никогда не перезаписывается.
curl -s -X POST 'localhost:8000/api/v1/admin/screens/main_menu/rollback?to_version=1' | jq '{version}'
```

Другие админские операции (все есть в Swagger):

```bash
curl -s -X POST localhost:8000/api/v1/admin/screens/validate -H 'content-type: application/json' \
  -d '{"name":"x","layout":{"blocks":[{"id":"a","type":"carousel"}]}}'          # → {"valid":false,"errors":[…]}
curl -s localhost:8000/api/v1/admin/screens                                       # актуальное состояние по name+variant
curl -s localhost:8000/api/v1/admin/screens/main_menu/versions                    # история
# черновик → ревью → публикация (черновики невидимы пользователям, пока не опубликованы)
curl -s -X PUT localhost:8000/api/v1/admin/screens/main_menu -H 'content-type: application/json' -d '{"status":"draft","layout":{…}}'
curl -s -X POST 'localhost:8000/api/v1/admin/screens/main_menu/publish?version=4'
# A/B-тест: создаём вариант B; пользователи делятся детерминированно по Telegram id
curl -s -X POST localhost:8000/api/v1/admin/screens -H 'content-type: application/json' -d '{"name":"main_menu","variant":"B","layout":{…}}'
curl -s 'localhost:8000/api/v1/analytics/ab?days=7'                               # CTR по вариантам
```

### Правило персонализации (видно прямо в JSON)

`main_menu` содержит `unread_block` (`boost_on: "unread"`) и `notes_block` (`boost_on: "audio_notes"`). Рендерер определяет главный интерес
пользователя по истории (заметок/аудио больше, чем непрочитанного → `audio_notes`, иначе `unread`) и поднимает подходящий блок сразу под закреплённый
заголовок. Ответ сообщает, что произошло: `"meta": {"top_interest": "unread", "boosted_blocks": ["unread_block"]}`.

## Обзор REST API

**Go core (`:8080`)**

| | |
|---|---|
| `GET /api/v1/ui/screen/{screen_name}?user_id=&first_name=&q=&tag=&filter=&bookmark_id=&variant=&track=0` | готовый BDUI JSON (`components`: `text`, `button_grid`, `divider`) |
| `POST /api/v1/ui/events` `{user_id, screen, version, variant, button_id}` | сообщить о клике из любого BDUI-клиента |
| `POST /api/v1/bookmarks` `{user_id, text}` | сохранить ссылку или заметку (URL → загружается и автоматически тегируется) |
| `GET /api/v1/bookmarks?user_id=&q=&tag=&filter=unread\|notes` | список/поиск (полнотекстовый поиск Postgres) |

**Python admin (`:8000`, Swagger `/docs`)**

| | |
|---|---|
| `POST/GET/PUT/DELETE /api/v1/admin/screens[/{name}]` | CRUD; `PUT` = новая версия; `?variant=`, `?version=` |
| `GET …/{name}/versions`, `POST …/{name}/publish`, `POST …/{name}/rollback`, `POST …/validate` | жизненный цикл |
| `POST /api/v1/content/enrich` `{url?, text?, save?}` | заголовок, описание, домен, язык, теги, категория, ключевые слова |
| `GET /api/v1/analytics/ctr`, `/ab`, `/search` | CTR по кнопкам и по вариантам; объём поиска, доля запросов без результатов, средняя/p95 задержка, топ запросов |

```bash
curl -s -X POST localhost:8000/api/v1/content/enrich -H 'content-type: application/json' \
  -d '{"text":"Write a postgres migration adding a GIN index on the tsvector column"}' | jq '{tags,category}'
# {"tags":["postgres","migration","gin","index", …],"category":"programming"}
```

Обогащение работает **офлайн** (TF-IDF по заголовку/описанию/meta keywords/тексту; корпус для IDF строится из ранее сохранённых `content_metadata`, плюс категории по правилам).
Задайте `LLM_API_URL` + `LLM_API_KEY` (+ `LLM_MODEL`) для любого OpenAI-совместимого эндпоинта, чтобы теги сначала предлагала LLM; при сбое сервис молча возвращается к TF-IDF.

## Поведение бота

| Ввод | Результат |
|---|---|
| `/start`, `/menu` | экран `main_menu` |
| URL | сохраняется как *ссылка*, страница загружается, заполняются заголовок/описание/теги, показывается `bookmark_card` |
| другой текст, `/note …` | сохраняется как *заметка*, автоматически тегируется |
| голосовое сообщение | сохраняется как *аудио*-заметка |
| `/search слово` или кнопка 🔎, затем текст | `search_results` (полнотекстовый поиск Postgres с ранжированием) |
| любая кнопка | клик записывается → `navigate` (сообщение редактируется на месте), `callback` (прочитано/не прочитано, удалить) или `prompt` |

## Структура проекта

```text
bdui-smart-bookmarks/
├── docker-compose.yml  Makefile  .env.example
├── migrations/            001_schema.sql  002_indexes.sql  003_demo_data.sql  (монтируются в initdb postgres)
├── scripts/               explain_demo.sh  bench_queries.sql
├── docs/                  architecture.md  query_optimization.md  explain_output.txt
├── go-core-service/
│   ├── cmd/server         main (флаг: -seed-only)
│   └── internal/          model · store (mongo, postgres) · bdui (рендерер) · service · api · bot · seed (+ screens/*.json) · enrich
└── python-admin-service/
    ├── app/               schemas · screens · enrich · fetcher · keywords · analytics · main
    └── tests/
```

## Тестирование

`make test` запускает оба набора тестов без каких-либо баз данных:

* **Go** (`-race`): рендерер (шаблоны, HTML-экранирование, `show_if`, правила boost для «читателя» и «любителя заметок», A/B-распределение, выбор версии/черновика, изоляция пользователей, неизвестный тип блока), REST-обработчики через `httptest` и **бот end-to-end через настоящий HTTP API** (сохранение ссылки → карточка → прочитано → удаление, сценарий запроса поиска, аналитика кликов, «изменили экран — изменился бот»).
* **Python**: CRUD экранов/версии/откат/варианты/валидация (параметризованные невалидные макеты), обогащение (HTML-фикстура, заметки, SSRF-защита, лимиты редиректов и размера, LLM + фолбэк, поведение TF-IDF), эндпоинты аналитики с фейковым PG и **контрактный тест**, проверяющий экраны по умолчанию из Go по схеме админки.

Сам SQL (запрос FTS, агрегаты CTR/поиска) покрывается запуском стека: скрипт бенчмарка и команды выше выполняют его на настоящем PostgreSQL.

## Известные ограничения / дальнейшие шаги

* Админский API и аналитика защищаются только общим ключом (`ADMIN_API_KEY`, заголовок `X-API-Key`); для внешней публикации добавьте OIDC.
* Токены callback-кнопок бота хранятся в памяти (20 000 последних); после перезапуска бота старые кнопки отвечают «expired — send /menu».
* URL-кнопки Telegram не могут сообщать о кликах (только показы).
* `user_id` в REST API — доверенный параметр запроса; в Telegram-пути пользователя аутентифицирует сам Telegram.
* При больших объёмах событий: партиционируйте `ui_click_events` по месяцам и предагрегируйте CTR.

---

<a id="en"></a>

# BDUI Smart Bookmarks

A **Backend-Driven UI (BDUI)** service plus a **Smart Saved Messages Telegram bot**. The bot contains *no hard-coded menus*: every
message and inline keyboard is drawn from JSON screens that live in MongoDB, are personalised per user from PostgreSQL, and can be
edited at runtime through a FastAPI admin API — **no redeploy, no restart**.

| | |
|---|---|
| **go-core-service** | Go + Gin. BDUI delivery API, rules engine, bookmark API, Telegram client (`go-telegram-bot-api`). |
| **python-admin-service** | Python + FastAPI. Screen CRUD / validation / versioning / rollback, content enrichment (TF-IDF, optional LLM), CTR & search analytics. Swagger at `/docs`. |
| **PostgreSQL 16** | `users`, `bookmarks` (generated `tsvector` + GIN), `tags`, `bookmark_tags`, `ui_click_events`. |
| **MongoDB 7** | `ui_screens` (versioned screen documents), `content_metadata` (parsed link metadata). |

## Architecture

```text
                    ┌──────────────┐
   Telegram user ◄──►  Telegram bot │   (thin client: text + inline keyboard from JSON)
                    └──────┬───────┘
                           │ HTTP  GET /api/v1/ui/screen/{name}?user_id=…
                 ┌─────────▼──────────────────────────────┐        POST /content/enrich
                 │ go-core-service :8080                   │───────────────────────────────┐
                 │  Renderer: templates · show_if · user    │                               │
                 │  rules (boost) · A/B variants · lists    │                               │
                 └───────┬───────────────────┬─────────────┘                               │
        published screens│                   │ user data, stats,                           │
                         │                   │ impressions / clicks / searches             │
                 ┌───────▼───────┐   ┌───────▼────────┐                          ┌─────────▼────────────┐
                 │   MongoDB     │   │  PostgreSQL    │◄─────── read ────────────│ python-admin :8000   │
                 │ ui_screens    │◄──┼────────────────┼──── write versions ──────│ screens CRUD/version │
                 │ content_meta- │◄──┼────────────────┼──── write metadata ──────│ enrichment · analytics│
                 │ data          │   │                │                          └──────────▲───────────┘
                 └───────────────┘   └────────────────┘                                     │
                                                                          curl / Swagger / CI (admin)
```

The same diagram as Mermaid, request flow, document schema and security notes: [docs/architecture.md](docs/architecture.md).

### Why PostgreSQL *and* MongoDB?

| Data | Shape | Store | Reason |
|---|---|---|---|
| users, bookmarks, tags, bookmark↔tag, click events | fixed schema, relations, aggregates | **PostgreSQL** | FKs and `UNIQUE (user_id, name)` guard integrity; many-to-many tag filters are joins; full-text search (`tsvector` + GIN, ranking) and CTR/A-B reports (`GROUP BY … FILTER`, `percentile_cont`) are what SQL is good at. |
| BDUI screens | deeply nested, heterogeneous widget trees that evolve every sprint | **MongoDB** | A screen is one self-contained document read in a single lookup; adding a new block/field needs **no migration**; versions/variants are just more documents. |
| enrichment output | different fields per page (OpenGraph, keywords, language…) | **MongoDB** | schemaless metadata, upserted by URL, also feeds the IDF corpus. |

Each database does what it is best at, the contract between them is only IDs/names (`screen_name`, `button_id`), and a UI change never touches the relational schema.

## Quick start

Requirements: Docker (compose v2). For tests without Docker: Go ≥ 1.25 and Python ≥ 3.9.

```bash
git clone … && cd bdui-smart-bookmarks
make up            # copies .env.example → .env, builds & starts postgres, mongo, go-core, python-admin
```

* Go API: <http://localhost:8080/api/v1/ui/screen/main_menu?user_id=1>
* Swagger / OpenAPI: <http://localhost:8000/docs> (raw: `/openapi.json`)
* Default screens (`main_menu`, `bookmark_card`, `search_results`, `tag_filter`) are **seeded into MongoDB on Go startup**; Postgres gets a demo user (`telegram_id = 1`) from `migrations/003_demo_data.sql`. `make seed` re-runs both idempotently.
* **Telegram bot:** create a bot with @BotFather, put the token in `.env` (`TELEGRAM_BOT_TOKEN=…`), run `make up` again, send `/start`. Without a token the REST API runs alone, which is enough for everything below.
* Port clash? Change `POSTGRES_PORT`, `MONGO_PORT`, `GO_CORE_PORT`, `PYTHON_ADMIN_PORT` in `.env`.

### Make targets

| | |
|---|---|
| `make up` / `down` / `logs` | run the stack |
| `make test` | `go test ./... -race` **and** `pytest` (no databases needed: fakes + mongomock) |
| `make seed` | (re)seed default screens + demo user |
| `make explain` | rebuild the `EXPLAIN ANALYZE` before/after benchmark ([docs/query_optimization.md](docs/query_optimization.md)) |

## See a BDUI change reach the bot without a restart

```bash
# 1. What does the demo user (Telegram id 1) get today? Note "version": 1 and the pinned header.
curl -s 'localhost:8080/api/v1/ui/screen/main_menu?user_id=1&first_name=Demo' | jq '{version, meta, header: .components[0].text}'

# 2. Publish version 2 of main_menu through the admin API (new header, one extra button).
curl -s -X PUT localhost:8000/api/v1/admin/screens/main_menu -H 'content-type: application/json' -d '{
  "description": "spring campaign",
  "layout": { "parse_mode": "HTML", "blocks": [
    {"id":"header","type":"text","pinned":true,
     "text":"🌸 <b>Spring sale of ideas</b>\nHi {{user.first_name}}, {{stats.unread}} unread items waiting."},
    {"id":"recent_list","type":"bookmark_list","show_if":"has_bookmarks","text":"<b>🕘 Latest</b>",
     "source":{"type":"recent","limit":3}},
    {"id":"actions","type":"button_grid","columns":2,"buttons":[
      {"id":"btn_search","text":"🔎 Find","action":{"type":"prompt","mode":"search","text":"Keywords?"}},
      {"id":"btn_tags","text":"🏷 Topics","action":{"type":"navigate","screen":"tag_filter"}},
      {"id":"btn_new","text":"✨ NEW: unread","action":{"type":"navigate","screen":"search_results","params":{"filter":"unread"}}}]}]}}' | jq '{name,version,status}'

# 3. Same request as step 1 — the Go service now serves version 2. Send /menu to the bot: new header, new buttons.
curl -s 'localhost:8080/api/v1/ui/screen/main_menu?user_id=1&first_name=Demo' | jq '{version, header: .components[0].text}'

# 4. Oops? Roll back (creates version 3 = copy of version 1). Nothing is ever overwritten.
curl -s -X POST 'localhost:8000/api/v1/admin/screens/main_menu/rollback?to_version=1' | jq '{version}'
```

Other admin operations (all in Swagger):

```bash
curl -s -X POST localhost:8000/api/v1/admin/screens/validate -H 'content-type: application/json' \
  -d '{"name":"x","layout":{"blocks":[{"id":"a","type":"carousel"}]}}'          # → {"valid":false,"errors":[…]}
curl -s localhost:8000/api/v1/admin/screens                                       # latest state per name+variant
curl -s localhost:8000/api/v1/admin/screens/main_menu/versions                    # history
# draft → review → publish (drafts are invisible to users until published)
curl -s -X PUT localhost:8000/api/v1/admin/screens/main_menu -H 'content-type: application/json' -d '{"status":"draft","layout":{…}}'
curl -s -X POST 'localhost:8000/api/v1/admin/screens/main_menu/publish?version=4'
# A/B test: create variant B; users are split deterministically by Telegram id
curl -s -X POST localhost:8000/api/v1/admin/screens -H 'content-type: application/json' -d '{"name":"main_menu","variant":"B","layout":{…}}'
curl -s 'localhost:8000/api/v1/analytics/ab?days=7'                               # CTR per variant
```

### Personalisation rule (visible in the JSON)

`main_menu` contains an `unread_block` (`boost_on: "unread"`) and a `notes_block` (`boost_on: "audio_notes"`). The renderer computes the user's
dominant interest from history (more notes/audio than unread items → `audio_notes`, otherwise `unread`) and moves the matching block right under the
pinned header. The response says what happened: `"meta": {"top_interest": "unread", "boosted_blocks": ["unread_block"]}`.

## REST API summary

**Go core (`:8080`)**

| | |
|---|---|
| `GET /api/v1/ui/screen/{screen_name}?user_id=&first_name=&q=&tag=&filter=&bookmark_id=&variant=&track=0` | resolved BDUI JSON (`components`: `text`, `button_grid`, `divider`) |
| `POST /api/v1/ui/events` `{user_id, screen, version, variant, button_id}` | report a click from any BDUI client |
| `POST /api/v1/bookmarks` `{user_id, text}` | save link or note (URL → fetched & auto-tagged) |
| `GET /api/v1/bookmarks?user_id=&q=&tag=&filter=unread\|notes` | list/search (Postgres FTS) |

**Python admin (`:8000`, Swagger `/docs`)**

| | |
|---|---|
| `POST/GET/PUT/DELETE /api/v1/admin/screens[/{name}]` | CRUD; `PUT` = new version; `?variant=`, `?version=` |
| `GET …/{name}/versions`, `POST …/{name}/publish`, `POST …/{name}/rollback`, `POST …/validate` | lifecycle |
| `POST /api/v1/content/enrich` `{url?, text?, save?}` | title, description, domain, language, tags, category, keywords |
| `GET /api/v1/analytics/ctr`, `/ab`, `/search` | CTR per button, per variant; search volume, zero-result rate, avg/p95 latency, top queries |

```bash
curl -s -X POST localhost:8000/api/v1/content/enrich -H 'content-type: application/json' \
  -d '{"text":"Write a postgres migration adding a GIN index on the tsvector column"}' | jq '{tags,category}'
# {"tags":["postgres","migration","gin","index", …],"category":"programming"}
```

Enrichment works **offline** (TF-IDF over title/description/meta keywords/body with an IDF corpus built from previously saved `content_metadata`, plus rule-based categories).
Set `LLM_API_URL` + `LLM_API_KEY` (+ `LLM_MODEL`) for any OpenAI-compatible endpoint to have an LLM propose tags first; failures silently fall back to TF-IDF.

## Bot behaviour

| Input | Result |
|---|---|
| `/start`, `/menu` | `main_menu` screen |
| a URL | saved as *link*, page fetched, title/description/tags filled in, `bookmark_card` shown |
| other text, `/note …` | saved as *note*, auto-tagged |
| voice message | saved as *audio* note |
| `/search kw` or 🔎 button then text | `search_results` (Postgres full-text, ranked) |
| any button | click logged → `navigate` (message edited in place), `callback` (mark read/unread, delete) or `prompt` |

## Project layout

```text
bdui-smart-bookmarks/
├── docker-compose.yml  Makefile  .env.example
├── migrations/            001_schema.sql  002_indexes.sql  003_demo_data.sql  (mounted into postgres initdb)
├── scripts/               explain_demo.sh  bench_queries.sql
├── docs/                  architecture.md  query_optimization.md  explain_output.txt
├── go-core-service/
│   ├── cmd/server         main (flags: -seed-only)
│   └── internal/          model · store (mongo, postgres) · bdui (renderer) · service · api · bot · seed (+ screens/*.json) · enrich
└── python-admin-service/
    ├── app/               schemas · screens · enrich · fetcher · keywords · analytics · main
    └── tests/
```

## Testing

`make test` runs both suites without any database:

* **Go** (`-race`): renderer (templating, HTML escaping, `show_if`, boost rules for reader vs note-taker, A/B bucketing, version/draft selection, tenant isolation, unknown block type), REST handlers via `httptest`, and the **bot end-to-end through the real HTTP API** (save link → card → mark read → delete, search prompt flow, click analytics, "edit the screen, bot changes").
* **Python**: screen CRUD/versioning/rollback/variants/validation (parametrised invalid layouts), enrichment (HTML fixture, notes, SSRF guard, redirect/size limits, LLM + fallback, TF-IDF behaviour), analytics endpoints with a fake PG, and a **contract test** validating the Go seed screens against the admin schema.

SQL itself (FTS query, CTR/search aggregates) is covered by running the stack: the benchmark script and the smoke commands above execute it against real PostgreSQL.

## Known limitations / next steps

* The admin API and analytics are protected only by a shared key (`ADMIN_API_KEY`, `X-API-Key` header); add OIDC before exposing them publicly.
* Bot callback tokens live in memory (20 000 most recent); after a bot restart old buttons answer "expired — send /menu".
* Telegram URL buttons can't report clicks (impressions only).
* The user id in the REST API is a trusted query parameter; the Telegram path is authenticated by Telegram itself.
* For large event volumes: partition `ui_click_events` by month and pre-aggregate CTR.
