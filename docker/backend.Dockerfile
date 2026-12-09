# Production image: the backend plus the built frontend, which it serves itself on one port
# (docs/hosting/). HTTPS comes from the server's own proxy, or the optional bundled Caddy.
# Build context: the repository root. The database migrations are compiled into the binary
# (`/eigenpost migrate`), so this one image is all a release publishes.
# The frontend and the Go binary build on the builder's own platform and the binary is cross-compiled,
# so an arm64 image needs no emulation; only the last stage is the target's.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /app
RUN corepack enable && corepack prepare pnpm@11.1.2 --activate
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY frontend/package.json frontend/
# The webmail and the admin app share these workspace packages.
COPY packages/ui/package.json packages/ui/
COPY packages/api/package.json packages/api/
COPY packages/i18n/package.json packages/i18n/
COPY packages/session/package.json packages/session/
COPY admin/package.json admin/
RUN pnpm install --frozen-lockfile
COPY packages/ packages/
COPY frontend/ frontend/
COPY admin/ admin/
# Same origin as the API: requests go to /api/... on the site itself.
ENV VITE_API_BASE_URL=""
RUN pnpm --filter frontend build
RUN pnpm --filter admin build
# Gzipped copies next to the text files; the backend sends them to clients that take gzip.
RUN find frontend/dist admin/dist -type f \( -name '*.html' -o -name '*.js' -o -name '*.css' -o -name '*.svg' -o -name '*.json' \) \
      -exec sh -c 'gzip -9 -c "$1" > "$1.gz"' _ {} \;

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
# The release, for how the webmail names itself to mail and calendar servers; empty says "dev".
ARG VERSION=
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X github.com/eigenpost/webmail/backend/internal/version.version=$VERSION" -o /out/eigenpost ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/eigenpost /eigenpost
COPY --from=web /app/frontend/dist /web
ENV EIGENPOST_WEB_DIR=/web
# Served only on the hosts admin.hosts lists.
COPY --from=web /app/admin/dist /web-admin
ENV EIGENPOST_ADMIN_WEB_DIR=/web-admin
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/eigenpost"]
