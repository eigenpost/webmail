#!/bin/sh
# Starts a disposable Stalwart ready to use: dev (mail/compose.yaml) and the integration tests
# (backend/compose.test.yaml). A new Stalwart only accepts being set up, and applies that after a
# restart, so this sets it up, restarts it, then hands over to the server itself.
#
# IMAP and submission have no TLS here, because a new server's certificate is self-signed and Eigenpost verifies them.
# Never use this for real mail.
set -eu

: "${STALWART_DOMAIN:=example.com}"
# A volume can outlive the last run, and an old file would say setup is over before it started.
rm -f "${STALWART_ADMIN_FILE:-/nonexistent}" "${STALWART_MAIL_ADMIN_KEY_FILE:-/nonexistent}"
config=/etc/stalwart/config.json
url=http://127.0.0.1:8080/jmap/
using='"using":["urn:ietf:params:jmap:core","urn:stalwart:jmap"]'

wait_up() {
  until curl -s -o /dev/null "$url"; do sleep 0.2; done
}

call() { # user:password, method calls
  curl -sS -u "$1" -H 'Content-Type: application/json' -d "{$using,\"methodCalls\":[$2]}" "$url"
}

setup_password=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
STALWART_RECOVERY_ADMIN="admin:$setup_password" /usr/local/bin/stalwart --config "$config" &
server=$!
wait_up
answer=$(call "admin:$setup_password" "[\"x:Bootstrap/set\",{\"update\":{\"singleton\":{\"serverHostname\":\"mail.$STALWART_DOMAIN\",\"defaultDomain\":\"$STALWART_DOMAIN\",\"requestTlsCertificate\":false,\"generateDkimKeys\":false}}},\"c1\"]")
secret=$(printf '%s' "$answer" | sed -n 's/.*"secret":"\([^"]*\)".*/\1/p')
[ -n "$secret" ] || { echo "stalwart setup: no administrator in the answer" >&2; exit 1; }
kill "$server"
wait "$server" || true

/usr/local/bin/stalwart --config "$config" &
server=$!
wait_up
admin="admin@$STALWART_DOMAIN:$secret"
call "$admin" '["x:NetworkListener/set",{"create":{"a":{"name":"imap","bind":{"[::]:143":true},"protocol":"imap","useTls":false}}},"c1"]' >/dev/null
call "$admin" '["x:NetworkListener/set",{"create":{"a":{"name":"submission","bind":{"[::]:587":true},"protocol":"smtp","useTls":false}}},"c1"]' >/dev/null
call "$admin" '["x:Imap/set",{"update":{"singleton":{"allowPlainTextAuth":true}}},"c1"]' >/dev/null
# Submission offers passwords only over TLS by default; here it has none, so allow them on any port but 25.
call "$admin" '["x:MtaStageAuth/set",{"update":{"singleton":{"saslMechanisms":{"match":{"0":{"if":"local_port != 25","then":"[plain, login, oauthbearer, xoauth2]"}},"else":"false"}}}},"c1"]' >/dev/null
domain=$(call "$admin" '["x:Domain/query",{},"c1"]' | sed -n 's/.*"ids":\["\([^"]*\)".*/\1/p')
# Dev only: mail for other domains goes to a local server (host:port) instead of the internet.
if [ -n "${STALWART_DEV_RELAY:-}" ]; then
  call "$admin" "[\"x:MtaRoute/set\",{\"create\":{\"r\":{\"@type\":\"Relay\",\"name\":\"dev-relay\",\"address\":\"${STALWART_DEV_RELAY%%:*}\",\"port\":${STALWART_DEV_RELAY##*:}}}},\"c1\"]" >/dev/null
  call "$admin" '["x:MtaOutboundStrategy/set",{"update":{"singleton":{"route":{"match":{"0":{"if":"is_local_domain(rcpt_domain)","then":"'"'"'local'"'"'"}},"else":"'"'"'dev-relay'"'"'"}}}},"c1"]' >/dev/null
fi
if [ -n "${STALWART_DEV_USER:-}" ]; then
  name=${STALWART_DEV_USER%%:*}
  password=${STALWART_DEV_USER#*:}
  call "$admin" "[\"x:Account/set\",{\"create\":{\"a\":{\"@type\":\"User\",\"name\":\"$name\",\"domainId\":\"$domain\",\"credentials\":{\"0\":{\"@type\":\"Password\",\"secret\":\"$password\"}}}}},\"c1\"]" >/dev/null
fi
# The limited account invitations create mailboxes with, as docs/hosting/accounts.md describes, and its key.
if [ -n "${STALWART_MAIL_ADMIN_KEY_FILE:-}" ]; then
  permissions='{"@type":"Merge","enabledPermissions":{"sysAccountCreate":true,"sysAccountQuery":true,"sysDomainGet":true,"sysDomainQuery":true},"disabledPermissions":{}}'
  inviter_password=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  call "$admin" "[\"x:Account/set\",{\"create\":{\"a\":{\"@type\":\"User\",\"name\":\"mail-invites\",\"domainId\":\"$domain\",\"roles\":{\"@type\":\"User\"},\"permissions\":$permissions,\"credentials\":{\"0\":{\"@type\":\"Password\",\"secret\":\"$inviter_password\"}}}}},\"c1\"]" >/dev/null
  key=$(call "mail-invites@$STALWART_DOMAIN:$inviter_password" '["x:ApiKey/set",{"create":{"k":{"description":"Eigenpost invitations"}}},"c1"]' | sed -n 's/.*"secret":"\([^"]*\)".*/\1/p')
  [ -n "$key" ] || { echo "stalwart setup: no key in the answer" >&2; exit 1; }
  printf '%s' "$key" >"$STALWART_MAIL_ADMIN_KEY_FILE"
fi
kill "$server"
wait "$server" || true

# Written last: finding this file means setup is over.
if [ -n "${STALWART_ADMIN_FILE:-}" ]; then
  printf '%s' "$secret" >"$STALWART_ADMIN_FILE"
fi
exec /usr/local/bin/stalwart --config "$config"
