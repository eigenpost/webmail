.PHONY: dev dev-backend dev-frontend dev-docker dev-docker-logs dev-docker-down build build-backend build-frontend test test-backend test-frontend test-integration test-providers lint lint-backend lint-frontend seed

dev:
	@echo "Run 'make dev-backend' and 'make dev-frontend' in separate terminals."

# Full containerized dev stack (Postgres, Greenmail, migrations, default-folder
# seeding, and the backend/frontend themselves) — everything make dev-backend/
# dev-frontend/seed do separately, run together with one command and no local
# Go/Node/Postgres install required. Both backend and frontend hot-reload on source
# changes (see docker-compose.dev.yml's comments for how). Frontend at
# http://localhost:5173, backend at http://localhost:8080. Starts in the
# background; follow the output with `make dev-docker-logs`. (No --wait: it
# treats the one-shot seed service finishing as a failure.)
DEV_COMPOSE = docker compose -f docker-compose.dev.yml

dev-docker:
	$(DEV_COMPOSE) up --build --detach

dev-docker-logs:
	$(DEV_COMPOSE) logs --follow --tail 100

dev-docker-down:
	$(DEV_COMPOSE) down

# Dev convenience: Greenmail (the dev stack's, on localhost:3143) only provisions
# INBOX for a user, with nothing in it. This creates the usual
# Sent/Drafts/Trash/Junk/Archive set and appends a handful of sample messages (plain
# text, non-ASCII/quoted-printable, HTML, an attachment, one already-read) directly
# over IMAP, so manually clicking through the frontend isn't stuck with an empty
# INBOX. Requires the greenmail container to already be running
# (`docker compose -f docker-compose.dev.yml up -d greenmail`). Safe to
# re-run: folders are skipped if they already exist, and any folder that already has
# at least one message is left alone (pass FORCE=1 to reseed messages anyway).
seed:
	cd backend && go run ./cmd/seed $(if $(FORCE),-force)

dev-backend:
	cd backend && set -a && [ -f .env ] && . ./.env; set +a; go run ./cmd/server

dev-frontend:
	pnpm --filter frontend dev

build: build-backend build-frontend

build-backend:
	cd backend && go build -o ../bin/imapio ./cmd/server

build-frontend:
	pnpm --filter frontend build

test: test-backend test-frontend

test-backend:
	cd backend && go test -race ./...

# `timeout` is the only thing that can stop a worker stuck in a synchronous
# render loop; vitest's own test timeout can't fire in that case.
test-frontend:
	cd frontend && timeout 600 pnpm exec vitest run

# Integration tests against disposable Greenmail, Mailpit, Dovecot (Sieve) and
# Postgres (backend/docker-compose.test.yml). The tests run in a container on
# that compose network and reach every service by name, so nothing is published
# on the host and nothing can collide with a local Postgres or the dev stack.
# Run once before pushing.
TEST_COMPOSE = docker compose -f backend/docker-compose.test.yml

test-integration:
	$(TEST_COMPOSE) run --rm --build tests; status=$$?; $(TEST_COMPOSE) down --remove-orphans; exit $$status

# End-to-end checks against real mail providers (Gmail, Stalwart, ...): see
# backend/internal/providertest. Needs backend/.env.providers (copy
# backend/providers.env.example). Sends and deletes real mail.
test-providers:
	@[ -f backend/.env.providers ] || { echo "missing backend/.env.providers: cp backend/providers.env.example backend/.env.providers and fill it in"; exit 1; }
	cd backend && set -a && . ./.env.providers && set +a && go test -tags provider -count=1 -v ./internal/providertest/ $(if $(RUN),-run 'TestProviders/$(RUN)')

lint: lint-backend lint-frontend

lint-backend:
	cd backend && go vet ./...

lint-frontend:
	pnpm --filter frontend lint
