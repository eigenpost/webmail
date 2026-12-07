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
${T}internal:
${T}${T}IPs:
${T}${T}${T}- 0.0.0.0
${T}${T}IMAP:
${T}${T}${T}Enabled: true
${T}${T}${T}NoRequireSTARTTLS: true
${T}${T}ManageSieve:
${T}${T}${T}Enabled: true
${T}${T}${T}NoRequireSTARTTLS: true
${T}${T}Submission:
${T}${T}${T}Enabled: true
${T}${T}${T}NoRequireSTARTTLS: true
${T}${T}AccountHTTP:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1080
${T}${T}${T}Path: /account/
${T}${T}AdminHTTP:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1080
${T}${T}CalDAVHTTP:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1080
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

# A configuration written before calendars gets CalDAV: over HTTPS for phones on the public listener,
# and over plain HTTP on the internal one, where the webmail reaches it.
if ! grep -q CalDAVHTTPS "$CONF/mox.conf"; then
	awk -v T="$T" '
		{ print }
		$0 == T "public:" { listener = "public" }
		$0 == T "internal:" { listener = "internal" }
		listener == "public" && $0 == T T "MTASTSHTTPS:" { getline; print; print T T "CalDAVHTTPS:"; print T T T "Enabled: true" }
		listener == "internal" && $0 == T T "AdminHTTP:" { getline; print; getline; print; print T T "CalDAVHTTP:"; print T T T "Enabled: true"; print T T T "Port: 1080" }
	' "$CONF/mox.conf" >"$CONF/mox.conf.new"
	mv "$CONF/mox.conf.new" "$CONF/mox.conf"
fi

# mox runs as its own user and rewrites domains.conf when the dashboard changes it.
chown -R "$MOX_UID" /mox/state
exec mox -config "$CONF/mox.conf" serve
