SHELL := /bin/bash
COMPOSE ?= docker compose
VENV := python-admin-service/.venv

.PHONY: help up down logs build test test-go test-py seed explain env

help:            ## показать цели
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*## /\t/'

env:             ## создать .env из .env.example, если его нет
	@test -f .env || cp .env.example .env

up: env          ## собрать и запустить postgres, mongo, go-core, python-admin
	$(COMPOSE) up -d --build
	@echo "Go API:       http://localhost:8080/api/v1/ui/screen/main_menu?user_id=1"
	@echo "Admin/Swagger: http://localhost:8000/docs"

down:            ## остановить всё (добавьте -v вручную, чтобы удалить тома)
	$(COMPOSE) down

logs:            ## следить за логами сервисов
	$(COMPOSE) logs -f go-core python-admin

test: test-go test-py   ## запустить все модульные и интеграционные тесты

test-go:         ## go test ./... (базы данных не нужны)
	cd go-core-service && go test ./... -race -count=1

test-py:         ## pytest (mongomock + фиктивный PG, базы данных не нужны)
	@test -d $(VENV) || python3 -m venv $(VENV)
	$(VENV)/bin/pip install -q -r python-admin-service/requirements-dev.txt
	cd python-admin-service && .venv/bin/python -m pytest -q

seed:            ## (пере)загрузить экраны BDUI по умолчанию в MongoDB + демо-данные в Postgres
	$(COMPOSE) run --rm --no-deps go-core -seed-only
	$(COMPOSE) exec -T postgres sh -c 'psql -U $$POSTGRES_USER -d $$POSTGRES_DB' < migrations/003_demo_data.sql

explain:         ## воспроизвести docs/query_optimization.md (EXPLAIN ANALYZE до и после индексов)
	./scripts/explain_demo.sh
