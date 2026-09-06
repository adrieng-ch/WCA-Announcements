SHELL := /bin/bash
DATABASE_URL ?= postgres://wca:wca@localhost:5432/wca?sslmode=disable

.PHONY: db api web dev test sqlc build up down logs

db: ## start local Postgres
	docker compose up -d db

up: ## build + run the whole stack in containers (db + api + web)
	docker compose --profile full up --build -d

down: ## stop the containerised stack
	docker compose --profile full down

logs: ## tail the containerised api + web
	docker compose --profile full logs -f api web

api: ## run the Go API (needs Postgres up)
	cd api && DATABASE_URL="$(DATABASE_URL)" go run ./cmd/server

web: ## run the Next dev server
	cd web && pnpm dev

dev: db ## Postgres + API + web together
	$(MAKE) -j2 api web

test: ## Go tests + web typecheck
	cd api && go test ./...
	cd web && pnpm typecheck

build: ## build both
	cd api && go build -o bin/server ./cmd/server
	cd web && pnpm build

sqlc: ## regenerate internal/pg/db from queries.sql
	cd api && go run github.com/sqlc-dev/sqlc/cmd/sqlc@latest generate
