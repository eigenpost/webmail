.PHONY: dev dev-backend dev-frontend dev-docker dev-docker-down build build-backend build-frontend test test-backend test-providers test-frontend lint lint-backend lint-frontend seed

dev:
	@echo "Run 'make dev-backend' and 'make dev-frontend' in separate terminals."

# Full containerized dev stack (Postgres, Greenmail, migrations, default-folder
# seeding, and the backend/frontend themselves) — everything make dev-backend/
# dev-frontend/seed do separately, run together with one command and no local
# Go/Node/Postgres install required. Both backend and frontend hot-reload on source
# changes (see docker-compose.dev.yml's comments for how). Frontend at
# http://localhost:5173, backend at http://localhost:8080.
dev-docker:
	docker compose -f docker-compose.dev.yml up --build

dev-docker-down:
	docker compose -f docker-compose.dev.yml down

# Dev/test convenience: Greenmail (backend/docker-compose.test.yml) only provisions
# INBOX for a user, with nothing in it. This creates the usual
# Sent/Drafts/Trash/Junk/Archive set and appends a handful of sample messages (plain
# text, non-ASCII/quoted-printable, HTML, an attachment, one already-read) directly
# over IMAP, so manually clicking through the frontend isn't stuck with an empty
# INBOX. Requires the greenmail container to already be running
# (`docker compose -f backend/docker-compose.test.yml up -d greenmail`). Safe to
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

test: test-backend

test-backend:
	cd backend && go test ./...

# End-to-end checks against real mail providers (Gmail, Stalwart, ...): see
# backend/internal/providertest. Needs backend/.env.providers (copy
# backend/providers.env.example). Sends and deletes real mail.
test-providers:
	@[ -f backend/.env.providers ] || { echo "missing backend/.env.providers: cp backend/providers.env.example backend/.env.providers and fill it in"; exit 1; }
	cd backend && set -a && . ./.env.providers && set +a && go test -tags provider -count=1 -v ./internal/providertest/ $(if $(RUN),-run 'TestProviders/$(RUN)')

# frontend test runner not set up yet; add a `test` script to frontend/package.json when it is.

lint: lint-backend lint-frontend

lint-backend:
	cd backend && go vet ./...

lint-frontend:
	pnpm --filter frontend lint
