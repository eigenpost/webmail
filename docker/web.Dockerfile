# Production web: the built frontend served by Caddy, which also proxies /api to the
# backend and gets the HTTPS certificate (spec 016, T014). Build context: the repository root.
FROM node:22-alpine AS build
WORKDIR /app
RUN corepack enable && corepack prepare pnpm@11.1.2 --activate
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY frontend/package.json frontend/
RUN pnpm install --frozen-lockfile
COPY frontend/ frontend/
# Same origin as the API: requests go to /api/... on the site itself.
ENV VITE_API_BASE_URL=""
RUN pnpm --filter frontend build

FROM caddy:2.10.2-alpine
COPY docker/Caddyfile /etc/caddy/Caddyfile
COPY --from=build /app/frontend/dist /srv
