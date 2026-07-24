.PHONY: dev dev-backend dev-frontend build build-backend build-frontend test test-backend test-frontend lint lint-backend lint-frontend

dev:
	@echo "Run 'make dev-backend' and 'make dev-frontend' in separate terminals."

dev-backend:
	cd backend && go run ./cmd/server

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

# frontend test runner not set up yet; add a `test` script to frontend/package.json when it is.

lint: lint-backend lint-frontend

lint-backend:
	cd backend && go vet ./...

lint-frontend:
	pnpm --filter frontend lint
