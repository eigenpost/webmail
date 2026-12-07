#!/usr/bin/env bash
# Prepares a Stalwart server for Eigenpost: the mailbox Eigenpost's own mail comes from, the limited
# account invitations create mailboxes with, and an API key for each. Safe to run again: what
# exists is kept, and a key is only made when the env file doesn't already hold one.
#
#   scripts/setup-stalwart.sh --domain example.org --url https://mail.example.org/jmap/ \
#     --admin admin@example.org [--env-file .env.prod] [--allow-ip 203.0.113.7]
#
# The administrator's password is asked for and never stored; STALWART_ADMIN_PASSWORD supplies
# it for unattended runs. Keys go to the env file and are never printed.
set -euo pipefail

SENDER=no-reply
INVITER=mail-invites
ENV_FILE=.env.prod
DOMAIN='' URL='' ADMIN='' ALLOW_IP=''

die() { echo "error: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --domain) DOMAIN=${2:-}; shift 2 ;;
    --url) URL=${2:-}; shift 2 ;;
    --admin) ADMIN=${2:-}; shift 2 ;;
    --env-file) ENV_FILE=${2:-}; shift 2 ;;
    --allow-ip) ALLOW_IP=${2:-}; shift 2 ;;
    *) die "unknown option $1" ;;
  esac
done
[ -n "$DOMAIN" ] && [ -n "$URL" ] && [ -n "$ADMIN" ] || die "--domain, --url and --admin are required"
[[ "$DOMAIN" =~ ^[A-Za-z0-9.-]+$ ]] || die "$DOMAIN is not a domain"
[[ -z "$ALLOW_IP" || "$ALLOW_IP" =~ ^[0-9A-Fa-f:./]+$ ]] || die "$ALLOW_IP is not an address"
command -v curl >/dev/null || die "curl is required"

PASSWORD=${STALWART_ADMIN_PASSWORD:-}
if [ -z "$PASSWORD" ]; then
  read -rs -p "Stalwart password for $ADMIN: " PASSWORD </dev/tty
  echo
fi

USING='"using":["urn:ietf:params:jmap:core","urn:stalwart:jmap"]'

# One JMAP call as the administrator, or with a key as a second argument.
call() {
  local auth=(-u "$ADMIN:$PASSWORD")
  [ $# -lt 2 ] || auth=(-H "Authorization: Bearer $2")
  curl -sS --max-time 20 "${auth[@]}" -H 'Content-Type: application/json' \
    -d "{$USING,\"methodCalls\":[$1]}" "$URL"
}

first_id() { sed -n 's/.*"ids":\["\([^"]*\)".*/\1/p'; }

domain_id=$(call "[\"x:Domain/query\",{\"filter\":{\"name\":\"$DOMAIN\"}},\"c1\"]" | first_id)
[ -n "$domain_id" ] || die "$DOMAIN isn't on this server, or the administrator login was refused. Add the domain in Stalwart first."

# The id of an account, created with the given extra JSON if it doesn't exist.
ensure_account() {
  local name=$1 extra=$2 id answer
  id=$(call "[\"x:Account/query\",{\"filter\":{\"name\":\"$name\",\"domainId\":\"$domain_id\"}},\"c1\"]" | first_id)
  if [ -n "$id" ]; then
    echo "$name@$DOMAIN: already exists" >&2
    printf '%s' "$id"
    return
  fi
  answer=$(call "[\"x:Account/set\",{\"create\":{\"a\":{\"@type\":\"User\",\"name\":\"$name\",\"domainId\":\"$domain_id\",\"credentials\":{}$extra}}},\"c1\"]")
  id=$(printf '%s' "$answer" | sed -n 's/.*"created":{"a":{"id":"\([^"]*\)".*/\1/p')
  [ -n "$id" ] || die "couldn't create $name@$DOMAIN: $answer"
  echo "$name@$DOMAIN: created, with no password" >&2
  printf '%s' "$id"
}

new_key() {
  local id=$1 restriction='' answer key
  [ -z "$ALLOW_IP" ] || restriction=",\"allowedIps\":{\"$ALLOW_IP\":true}"
  answer=$(call "[\"x:ApiKey/set\",{\"accountId\":\"$id\",\"create\":{\"k\":{\"description\":\"Eigenpost\"$restriction}}},\"c1\"]")
  key=$(printf '%s' "$answer" | sed -n 's/.*"secret":"\([^"]*\)".*/\1/p')
  [ -n "$key" ] || die "couldn't create a key: $answer"
  printf '%s' "$key"
}

env_value() { [ -f "$ENV_FILE" ] && sed -n "s/^$1=//p" "$ENV_FILE" | tail -1 || true; }

# Sets a variable in the env file, in place when it's there, commented out or not.
set_env() {
  local name=$1 value=$2
  [ -f "$ENV_FILE" ] || { (umask 077 && : >"$ENV_FILE"); }
  if grep -qE "^#? *$name=" "$ENV_FILE"; then
    local tmp
    tmp=$(mktemp "$ENV_FILE.XXXXXX")
    NAME=$name VALUE=$value awk '
      !done && $0 ~ "^#? *" ENVIRON["NAME"] "=" { print ENVIRON["NAME"] "=" ENVIRON["VALUE"]; done=1; next }
      { print }' "$ENV_FILE" >"$tmp"
    chmod --reference="$ENV_FILE" "$tmp"
    mv "$tmp" "$ENV_FILE"
  else
    printf '%s=%s\n' "$name" "$value" >>"$ENV_FILE"
  fi
}

sender_id=$(ensure_account "$SENDER" '')
inviter_id=$(ensure_account "$INVITER" ',"roles":{"@type":"User"},"permissions":{"@type":"Merge","enabledPermissions":{"sysAccountCreate":true,"sysAccountQuery":true,"sysDomainGet":true,"sysDomainQuery":true},"disabledPermissions":{}}')

sender_key=$(env_value EIGENPOST_SYSTEM_MAIL_SECRET)
inviter_key=$(env_value EIGENPOST_MAIL_ADMIN_KEY)
new_sender='' new_inviter=''
[ -n "$sender_key" ] || { sender_key=$(new_key "$sender_id"); new_sender=1; }
[ -n "$inviter_key" ] || { inviter_key=$(new_key "$inviter_id"); new_inviter=1; }

# On Stalwart a key able to update accounts can take over the administrator, so anything but a
# refusal here stops the run with nothing written.
check=$(call '["x:Account/set",{"update":{"zzzzzzzz":{"description":"x"}}},"c1"]' "$inviter_key")
case "$check" in
  *'"error",{"type":"forbidden"'*) ;;
  *) die "the $INVITER key isn't limited as it must be (it needs sysAccountCreate, sysAccountQuery, sysDomainGet and sysDomainQuery, and never sysAccountUpdate). Nothing was written. The server answered: $check" ;;
esac
case "$(call "[\"x:Domain/query\",{\"filter\":{\"name\":\"$DOMAIN\"}},\"c1\"]" "$inviter_key")" in
  *"\"$domain_id\""*) ;;
  *) die "the $INVITER key can't see $DOMAIN. Nothing was written." ;;
esac

[ -z "$new_sender" ] || set_env EIGENPOST_SYSTEM_MAIL_SECRET "$sender_key"
[ -z "$new_inviter" ] || set_env EIGENPOST_MAIL_ADMIN_KEY "$inviter_key"
echo "Keys are in $ENV_FILE."

host=${URL#*://}
host=${host%%/*}
cat <<CONFIG

Add this to the operator file, then restart Eigenpost:

webmail: "https://$host"
systemMail:
  from: "Mail <$SENDER@$DOMAIN>"
  host: "$host"
  port: 465
  tls: "tls"
  username: "$SENDER@$DOMAIN"
  auth: token

And on the servers entry for $DOMAIN:

    manage:
      type: stalwart
      url: "$URL"
      invitations: true
CONFIG
