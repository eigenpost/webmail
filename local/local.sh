#!/bin/sh
# The pretend internet beside the dev stack (compose.yaml), from the repository root:
#   local.sh up      start it, write the zones, point the dev backend at its mox
#   local.sh dns     write the zones again, after a domain is added or a DKIM key rotated
#   local.sh down    stop it and point the dev backend back at the dev mox
#   local.sh reset   down, and forget mox's mail and configuration
set -eu

cd "$(dirname "$0")/.."
LOCAL=.dev/local
COMPOSE="docker compose -f local/compose.yaml"
BACKEND="docker compose -f backend/compose.yaml"
MOXCONF=/mox/state/config/mox.conf
HOST=mail.example.test
IP=192.0.2.10

say() { printf '%s\n' "$*"; }
die() {
	say "local: $*" >&2
	exit 1
}

# The webmail's secret at the local mox's identity service (mox-start.sh holds its hash): a throwaway for
# this pretend internet, passed only with the local operator file.
IDENTITY_SECRET=epcs_mnccMfXgCga8TgcZJimmJLQJ_8g8smVI6abrP4IdL-8

# The dev backend, recreated with operator file $1; the rest of the dev stack is left as it is.
backend_with() {
	secret=
	[ "$1" = eigenpost.local.yaml ] && secret=$IDENTITY_SECRET
	EIGENPOST_DEV_IDENTITY_SECRET=$secret EIGENPOST_DEV_CONFIG=$1 $BACKEND up --detach --no-build backend
}

# The domains mox serves, from its domains.conf: the keys one tab in under Domains.
domains() {
	$COMPOSE exec -T mox sh -c 'awk "/^Domains:/{d=1;next} /^[^\t]/{d=0} d && /^\t[^\t]+:$/{sub(/^\t/,\"\");sub(/:$/,\"\");print}" /mox/state/config/domains.conf'
}

SERIAL=$(date +%s)

# Writes zone $1 from records file $2, with a new serial so CoreDNS reloads it.
write_zone() {
	SERIAL=$((SERIAL + 1))
	{
		printf '%s %s.\n%s 60\n' "\$ORIGIN" "$1" "\$TTL"
		printf '@ IN SOA ns.local. hostmaster.local. %s 60 60 600 60\n@ IN NS ns.local.\n' "$SERIAL"
		cat "$2"
	} >"$LOCAL/zones/db.$1"
}

# A zone for each domain mox serves, holding what mox asks to publish, and the mail host's own names.
# Before mox has its configuration, only the mail host's.
write_zones() {
	mkdir -p "$LOCAL/zones"
	list=example.test
	if $COMPOSE exec -T mox test -f /mox/state/config/domains.conf 2>/dev/null; then
		list=$(domains)
	fi
	{
		for d in $list; do
			printf '%s {\n\tfile /zones/db.%s {\n\t\treload 1s\n\t}\n\terrors\n}\n' "$d" "$d"
		done
		printf '2.0.192.in-addr.arpa {\n\tfile /zones/db.2.0.192.in-addr.arpa {\n\t\treload 1s\n\t}\n\terrors\n}\n'
		printf '. {\n\thosts {\n\t\t192.0.2.40 pebble\n\t}\n\terrors\n}\n'
	} >"$LOCAL/zones/Corefile"
	for d in $list; do
		: >"$LOCAL/zones/$d.records"
		if [ "$d" = example.test ]; then
			printf '%s. IN A %s\nadmin.example.test. IN A %s\n' "$HOST" "$IP" "$IP" >>"$LOCAL/zones/$d.records"
		fi
		if $COMPOSE exec -T mox test -f /mox/state/config/domains.conf 2>/dev/null; then
			$COMPOSE exec -T mox mox -config "$MOXCONF" config dnsrecords "$d" >>"$LOCAL/zones/$d.records"
		fi
		write_zone "$d" "$LOCAL/zones/$d.records"
	done
	printf '10 IN PTR %s.\n' "$HOST" >"$LOCAL/zones/reverse.records"
	write_zone 2.0.192.in-addr.arpa "$LOCAL/zones/reverse.records"
	say "Zones written: $list"
}

# mox trusts the CA's own API certificate and every root the CA has had: the root changes on each start,
# and certificates from an earlier one stay in use until they expire.
keep_roots() {
	mkdir -p "$LOCAL/ca"
	$COMPOSE cp pebble:/test/certs/pebble.minica.pem "$LOCAL/ca/minica.pem"
	tries=0
	until root=$(docker run --rm --network imapio-local_internet -v "$PWD/$LOCAL/ca:/ca:ro" curlimages/curl:8.11.1 \
		-sf --cacert /ca/minica.pem https://pebble:15000/roots/0); do
		tries=$((tries + 1))
		[ "$tries" -lt 15 ] || die "the CA did not answer"
		sleep 1
	done
	[ -f "$LOCAL/ca/roots.pem" ] || : >"$LOCAL/ca/roots.pem"
	if ! grep -qF "$(printf '%s\n' "$root" | sed -n 2p)" "$LOCAL/ca/roots.pem"; then
		printf '%s\n' "$root" >>"$LOCAL/ca/roots.pem"
	fi
	cat "$LOCAL/ca/minica.pem" "$LOCAL/ca/roots.pem" >"$LOCAL/ca/ca.pem"
}

case ${1:-} in
up)
	docker network inspect imapio >/dev/null 2>&1 || die "the dev stack isn't up; run make up first"
	write_zones
	$COMPOSE up --detach dns pebble
	keep_roots
	$COMPOSE up --detach --wait mox
	write_zones
	backend_with eigenpost.local.yaml
	say "mox is at $HOST; its admin at https://$HOST:1443/admin/ inside the network. Check the records with:"
	say "  docker compose -f local/compose.yaml exec mox mox -config $MOXCONF config dnscheck example.test"
	;;
dns)
	write_zones
	;;
down)
	$COMPOSE down
	backend_with eigenpost.dev.yaml
	;;
caldav-check)
	# An independent CalDAV client against mox: on the internal listener over HTTPS, as the webmail reaches it, and
	# over HTTPS on the public one from /.well-known/caldav, as a phone does.
	check() {
		docker run --rm --network "$1" ${2:+--add-host "$2"} -v "$PWD/local/caldav-check.py:/check.py:ro" \
			-v "$PWD/$LOCAL/ca/roots.pem:/roots.pem:ro" -e CALDAV_CA=/roots.pem python:3.12-slim \
			sh -c "pip install --quiet --disable-pip-version-check --root-user-action=ignore caldav==1.4.0 icalendar==5.0.13 && python /check.py $3 postmaster@example.test testpass"
	}
	say "internal listener"
	check imapio "" "https://$HOST:1443/dav/cal/"
	say "public listener, from /.well-known/caldav"
	check imapio-local_internet "$HOST:192.0.2.10" "https://$HOST/.well-known/caldav"
	;;
reset)
	$COMPOSE down --volumes
	rm -rf "$LOCAL"
	backend_with eigenpost.dev.yaml
	;;
*)
	die "usage: local.sh up|dns|down|reset|caldav-check"
	;;
esac
