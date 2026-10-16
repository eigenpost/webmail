# Production backend: a static binary in a minimal image (spec 016, T014).
# Build context: the repository root.
FROM golang:1.25 AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/imapio ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/imapio /imapio
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/imapio"]
