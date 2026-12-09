#!/bin/sh
# Starts the local mox (compose.yaml). On the first start it writes mox's configuration the way the
# install does: example.test with its postmaster, two DKIM keys, certificates from the local CA, calendars
# over CalDAV, and
# the dev admin password `moxadmin` (backend/dev-mox-admin-password), and the postmaster mailbox's
# dev password `testpass`, as Greenmail's test account has.
set -eu

CONF=/mox/state/config
DOMAIN=example.test
HOST=mail.example.test
POSTMASTER=postmaster@$DOMAIN
MOX_UID=50025
T=$(printf '\t')

mkdir -p "$CONF/dkim" /mox/state/data

# The listener the webmail uses, encrypted although it never leaves the machine: STARTTLS required on IMAP,
# submission and ManageSieve, and the account, admin and calendar interfaces over HTTPS only, with the
# certificate the public listener has. Port 1443, since the public listener holds 443. Its own addresses, as
# loopback is on a real install: the address on the webmail's network, found at each start since Docker may
# change it, and loopback for the health check. Not 0.0.0.0, which would take the public address's port 443
# for the certificate challenge.
internal_listener() {
	cat <<EOF
${T}internal:
${T}${T}IPs:
${T}${T}${T}- 127.0.0.1
${T}${T}${T}- $WEBMAIL_IP
${T}${T}TLS:
${T}${T}${T}ACME: acme
${T}${T}IMAP:
${T}${T}${T}Enabled: true
${T}${T}ManageSieve:
${T}${T}${T}Enabled: true
${T}${T}Submission:
${T}${T}${T}Enabled: true
${T}${T}AccountHTTPS:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1443
${T}${T}${T}Path: /account/
${T}${T}AdminHTTPS:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1443
${T}${T}CalDAVHTTPS:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1443
EOF
}

WEBMAIL_IP=$(ip -4 -o addr show | awk '{ sub(/\/.*/, "", $4); print $4 }' | grep -v -e '^127\.' -e '^192\.0\.2\.' | head -n 1)
[ -n "$WEBMAIL_IP" ] || { echo "mox-start: no address on the webmail's network" >&2; exit 1; }

if ! [ -f "$CONF/mox.conf" ]; then
	year=$(date +%Y)
	for s in a b; do
		mox dkim genrsa >"$CONF/dkim/$year$s._domainkey.$DOMAIN.rsa2048.privatekey.pkcs8.pem"
	done
	cat >"$CONF/mox.conf" <<EOF
DataDir: ../data
User: $MOX_UID
LogLevel: info
Hostname: $HOST
AdminPasswordFile: adminpasswd
TLS:
${T}CA:
${T}${T}AdditionalToSystem: true
${T}${T}CertFiles:
${T}${T}${T}- /mox/ca/ca.pem
ACME:
${T}acme:
${T}${T}DirectoryURL: https://pebble:14000/dir
${T}${T}ContactEmail: $POSTMASTER
Listeners:
${T}public:
${T}${T}IPs:
${T}${T}${T}- 192.0.2.10
${T}${T}TLS:
${T}${T}${T}ACME: acme
${T}${T}SMTP:
${T}${T}${T}Enabled: true
${T}${T}Submissions:
${T}${T}${T}Enabled: true
${T}${T}IMAPS:
${T}${T}${T}Enabled: true
${T}${T}AutoconfigHTTPS:
${T}${T}${T}Enabled: true
${T}${T}MTASTSHTTPS:
${T}${T}${T}Enabled: true
${T}${T}CalDAVHTTPS:
${T}${T}${T}Enabled: true
${T}${T}WebserverHTTP:
${T}${T}${T}Enabled: true
${T}${T}WebserverHTTPS:
${T}${T}${T}Enabled: true
$(internal_listener)
Postmaster:
${T}Account: $POSTMASTER
${T}Mailbox: Postmaster
HostTLSRPT:
${T}Account: $POSTMASTER
${T}Mailbox: TLSRPT
${T}Localpart: tlsreports
EOF
	cat >"$CONF/domains.conf" <<EOF
Domains:
${T}$DOMAIN:
${T}${T}LocalpartCatchallSeparator: +
${T}${T}DKIM:
${T}${T}${T}Selectors:
${T}${T}${T}${T}${year}a:
${T}${T}${T}${T}${T}Expiration: 72h
${T}${T}${T}${T}${T}PrivateKeyFile: dkim/${year}a._domainkey.$DOMAIN.rsa2048.privatekey.pkcs8.pem
${T}${T}${T}${T}${year}b:
${T}${T}${T}${T}${T}Expiration: 72h
${T}${T}${T}${T}${T}PrivateKeyFile: dkim/${year}b._domainkey.$DOMAIN.rsa2048.privatekey.pkcs8.pem
${T}${T}${T}Sign:
${T}${T}${T}${T}- ${year}a
${T}${T}DMARC:
${T}${T}${T}Localpart: dmarcreports
${T}${T}${T}Account: $POSTMASTER
${T}${T}${T}Mailbox: DMARC
${T}${T}MTASTS:
${T}${T}${T}PolicyID: $(date -u +%Y%m%dT%H%M%S)
${T}${T}${T}Mode: enforce
${T}${T}${T}MaxAge: 24h0m0s
${T}${T}${T}MX:
${T}${T}${T}${T}- $HOST
${T}${T}TLSRPT:
${T}${T}${T}Localpart: tlsreports
${T}${T}${T}Account: $POSTMASTER
${T}${T}${T}Mailbox: TLSRPT
Accounts:
${T}$POSTMASTER:
${T}${T}Domain: $DOMAIN
${T}${T}Destinations:
${T}${T}${T}$POSTMASTER: nil
${T}${T}RejectsMailbox: Rejects
${T}${T}JunkFilter:
${T}${T}${T}Threshold: 0.95
${T}${T}${T}Params:
${T}${T}${T}${T}Onegrams: true
${T}${T}${T}${T}MaxPower: 0.01
${T}${T}${T}${T}TopWords: 10
${T}${T}${T}${T}IgnoreWords: 0.1
${T}${T}${T}${T}RareWords: 2
${T}${T}AutomaticJunkFlags:
${T}${T}${T}Enabled: true
${T}${T}${T}JunkMailboxRegexp: ^(junk|spam)
${T}${T}${T}NeutralMailboxRegexp: ^(inbox|neutral|postmaster|dmarc|tlsrpt|rejects)
EOF
	printf 'moxadmin' | mox -config "$CONF/mox.conf" setadminpassword
	printf 'testpass' | mox -config "$CONF/mox.conf" setaccountpassword "$POSTMASTER"
fi

# A configuration written before calendars gets CalDAV over HTTPS on the public listener, for phones.
if ! grep -q "^${T}${T}CalDAVHTTPS:" "$CONF/mox.conf"; then
	awk -v T="$T" '
		{ print }
		$0 == T "public:" { listener = "public" }
		listener == "public" && $0 == T T "MTASTSHTTPS:" { getline; print; print T T "CalDAVHTTPS:"; print T T T "Enabled: true"; listener = "" }
	' "$CONF/mox.conf" >"$CONF/mox.conf.new"
	mv "$CONF/mox.conf.new" "$CONF/mox.conf"
fi

# The internal listener is written afresh at each start: a configuration from when it was plain gets the
# encrypted one, and its address follows Docker's.
internal_listener >"$CONF/internal.new"
awk -v T="$T" -v new="$CONF/internal.new" '
	$0 == T "internal:" { while ((getline line < new) > 0) print line; skip = 1; next }
	skip && /^[^\t]/ { skip = 0 }
	!skip { print }
' "$CONF/mox.conf" >"$CONF/mox.conf.new"
mv "$CONF/mox.conf.new" "$CONF/mox.conf"
rm "$CONF/internal.new"

# The webmail's client at the identity service, for token sign-in, app passwords and second factors, written
# afresh at each start. Its origins are the addresses the browser opens through the machine's web server
# (CONTRIBUTING.md), for passkeys. A throwaway for this pretend internet only: its secret is in local/local.sh.
awk '/^Identity:/{skip=1; next} skip && /^[^\t]/{skip=0} !skip' "$CONF/mox.conf" >"$CONF/mox.conf.new"
mv "$CONF/mox.conf.new" "$CONF/mox.conf"
cat >>"$CONF/mox.conf" <<EOF
Identity:
${T}Clients:
${T}${T}eigenpost-webmail:
${T}${T}${T}Name: Eigenpost webmail
${T}${T}${T}SecretHash: \$2a\$10\$8bmU4DKdimA1s7Uuu8VJiuX6CKu72s1z9munMT8fIvfGU5EEAlFYK
${T}${T}${T}Origins:
${T}${T}${T}${T}- https://mail.example.test
${T}${T}${T}${T}- https://admin.example.test
EOF

# mox runs as its own user and rewrites domains.conf when the dashboard changes it.
chown -R "$MOX_UID" /mox/state
exec mox -config "$CONF/mox.conf" serve
