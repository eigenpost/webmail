# Production image: the backend plus the built frontend, which it serves itself on one port
# (docs/deploy.md). HTTPS comes from the server's own proxy, or the optional bundled Caddy.
# Build context: the repository root.
FROM node:22-alpine AS web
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

FROM golang:1.25 AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/imapio ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/imapio /imapio
COPY --from=web /app/frontend/dist /web
ENV IMAPIO_WEB_DIR=/web
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/imapio"]
