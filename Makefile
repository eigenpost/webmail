GO_CACHES = docker volume create imapio-go-mod >/dev/null && docker volume create imapio-go-build >/dev/null

.PHONY: up down db-down logs seed dev-backend dev-frontend build build-backend build-frontend \
        test test-backend test-frontend test-integration test-providers lint lint-backend lint-frontend

DB       = docker compose -f database/compose.yaml
MAIL     = docker compose -f mail/compose.yaml
BACKEND  = docker compose -f backend/compose.yaml
FRONTEND = docker compose -f frontend/compose.yaml
TESTS    = docker compose -f backend/compose.test.yaml

# --- Dev stacks, one compose project each, on the shared `imapio` network ---
# http://localhost:5173; Greenmail test/testpass on :3143.

up:
	$(GO_CACHES)
	$(DB) up --detach --wait
	$(MAIL) up --detach --wait
	$(MAIL) run --rm --build seed
	$(BACKEND) run --rm migrate
	$(BACKEND) up --detach --build
	$(FRONTEND) up --detach

# Leaves the database running (its data persists either way); `make db-down` stops it.
down:
	$(FRONTEND) down
	$(BACKEND) down --remove-orphans
	$(MAIL) down --remove-orphans

db-down:
	$(DB) down

# make logs STACK=frontend (default: backend)
logs:
	docker compose -f $(or $(STACK),backend)/compose.yaml logs --follow --tail 100

# Sample folders and mail in Greenmail; FORCE=1 adds messages to non-empty folders.
seed:
	$(GO_CACHES)
	$(MAIL) run --rm seed go run ./cmd/seed $(if $(FORCE),-force)

# --- Without Docker (needs Go, Node, Postgres; backend reads backend/.env) ---

dev-backend:
	cd backend && set -a && { [ ! -f .env ] || . ./.env; } && set +a && go run ./cmd/server

dev-frontend:
	pnpm --filter frontend dev

# --- Build ---

build: build-backend build-frontend

build-backend:
	cd backend && go build -o ../bin/imapio ./cmd/server

build-frontend:
	pnpm --filter frontend build

# --- Tests ---

test: test-backend test-frontend

test-backend:
	cd backend && go test -race ./...

# timeout: a test stuck in a synchronous render loop blocks vitest's own timeout.
test-frontend:
	cd frontend && timeout 600 pnpm exec vitest run

# Runs in backend/compose.test.yaml's own network and always tears it down.
test-integration:
	$(GO_CACHES)
	$(TESTS) run --rm --build tests; status=$$?; $(TESTS) down --remove-orphans; exit $$status

# Real providers (backend/.env.providers, from providers.env.example). Sends and deletes real mail.
test-providers:
	@[ -f backend/.env.providers ] || { echo "missing backend/.env.providers (copy backend/providers.env.example)"; exit 1; }
	cd backend && set -a && . ./.env.providers && set +a && go test -tags provider -count=1 -v ./internal/providertest/ $(if $(RUN),-run 'TestProviders/$(RUN)')

lint: lint-backend lint-frontend

lint-backend:
	cd backend && go vet ./...

lint-frontend:
	pnpm --filter frontend lint
