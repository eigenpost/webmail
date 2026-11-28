# Production image: the backend plus the built frontend, which it serves itself on one port
# (docs/hosting/). HTTPS comes from the server's own proxy, or the optional bundled Caddy.
# Build context: the repository root.
# The frontend and the Go binary build on the builder's own platform and the binary is cross-compiled,
# so an arm64 image needs no emulation; only the last stage is the target's.
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /app
RUN corepack enable && corepack prepare pnpm@11.1.2 --activate
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY frontend/package.json frontend/
RUN pnpm install --frozen-lockfile
COPY frontend/ frontend/
# Same origin as the API: requests go to /api/... on the site itself.
ENV VITE_API_BASE_URL=""
RUN pnpm --filter frontend build
# Gzipped copies next to the text files; the backend sends them to clients that take gzip.
RUN find frontend/dist -type f \( -name '*.html' -o -name '*.js' -o -name '*.css' -o -name '*.svg' -o -name '*.json' \) \
      -exec sh -c 'gzip -9 -c "$1" > "$1.gz"' _ {} \;

FROM --platform=$BUILDPLATFORM golang:1.25 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/imapio ./cmd/server

# The database migrations of this same version, run by the stack's `migrate` service before the
# backend starts: `--target migrate`, published next to the webmail image. It stays above the last
# stage: a build without --target makes the last stage, which must be the webmail.
FROM migrate/migrate:v4.20.1 AS migrate
COPY backend/migrations /migrations
ENTRYPOINT ["sh", "-c", "migrate -path /migrations -database \"$IMAPIO_DATABASE_URL\" up"]

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/imapio /imapio
COPY --from=web /app/frontend/dist /web
ENV IMAPIO_WEB_DIR=/web
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/imapio"]
