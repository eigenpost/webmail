#!/bin/sh
# Starts a built webmail image the way the production stack does, on an empty Postgres: `migrate`
# brings the database up, a keyset is made, the server starts, and /healthz and the page answer.
# It catches an image that builds but doesn't run. Usage: docker/image-smoke.sh <image>
set -eu

image=${1:?usage: docker/image-smoke.sh <image>}
name=eigenpost-smoke-$$
work=$(mktemp -d)
url="postgres://eigenpost:eigenpost@$name-pg:5432/eigenpost?sslmode=disable"
# A throwaway key: the keyset made below and this run's database are discarded at the end.
master=$(head -c 32 /dev/urandom | base64)

cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then
		echo "--- server log"
		docker logs "$name" 2>&1 | tail -40 || true
	fi
	docker rm -f "$name" "$name-pg" >/dev/null 2>&1 || true
	docker network rm "$name" >/dev/null 2>&1 || true
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT INT TERM

docker network create "$name" >/dev/null
docker run -d --name "$name-pg" --network "$name" \
	-e POSTGRES_USER=eigenpost -e POSTGRES_PASSWORD=eigenpost -e POSTGRES_DB=eigenpost postgres:16-alpine >/dev/null
# Ask over TCP, not the socket: on first start the image runs a temporary server on the socket only, which
# answers ready and then restarts, so a socket check can pass while the network port still refuses.
tries=0
until docker exec "$name-pg" pg_isready -h 127.0.0.1 -U eigenpost -d eigenpost >/dev/null 2>&1; do
	tries=$((tries + 1))
	[ "$tries" -lt 60 ] || { echo "postgres did not start"; exit 1; }
	sleep 1
done

echo "--- migrate"
docker run --rm --network "$name" -e EIGENPOST_DATABASE_URL="$url" "$image" migrate
docker run --rm --network "$name" -e EIGENPOST_DATABASE_URL="$url" "$image" migrate | grep -q "already at version"

echo "--- keys init"
# The image runs as the distroless nonroot user, which must be able to write the keyset.
chmod 777 "$work"
docker run --rm -v "$work:/keys" -e EIGENPOST_MASTER_KEY="$master" "$image" keys init --out /keys/keyset.json

echo "--- server"
docker run -d --name "$name" --network "$name" -p 127.0.0.1::8080 -v "$work:/keys:ro" \
	-e EIGENPOST_ADDR=:8080 -e EIGENPOST_DATABASE_URL="$url" -e EIGENPOST_MASTER_KEY="$master" \
	-e EIGENPOST_KEYSET_FILE=/keys/keyset.json -e EIGENPOST_COOKIE_SECURE=false "$image" >/dev/null
port=$(docker port "$name" 8080/tcp | head -1 | sed 's/.*://')
tries=0
until curl -fsS -o /dev/null "http://127.0.0.1:$port/healthz"; do
	tries=$((tries + 1))
	[ "$tries" -lt 30 ] || { echo "/healthz did not answer"; exit 1; }
	sleep 1
done
curl -fsS "http://127.0.0.1:$port/" | grep -q '<div id="root"' || { echo "the page is not served"; exit 1; }
echo "image $image runs"
