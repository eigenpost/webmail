# Go toolchain for the dev and test stacks: the backend (hot reload with air),
# the seed tool and the integration tests. Source is bind-mounted, not copied.
# Debian, not Alpine, so `go test -race` has cgo.
FROM golang:1.25

RUN GOTOOLCHAIN=auto go install github.com/air-verse/air@v1.67.4

WORKDIR /src
