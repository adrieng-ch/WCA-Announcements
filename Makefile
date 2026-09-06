SHELL := /bin/bash
DATABASE_URL ?= postgres://wca:wca@localhost:5432/wca?sslmode=disable

.PHONY: db api web dev test sqlc build

db: ## start local Postgres
	docker compose up -d db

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
