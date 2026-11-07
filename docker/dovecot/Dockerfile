# ManageSieve (RFC 5804) and LMTP delivery through Sieve, for the Sieve tests and the
# dev stack: one test/testpass user.
# Debian's packages, because the official image's hardened layout is hard to
# reduce to a single test user.
FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends dovecot-core dovecot-lmtpd dovecot-managesieved dovecot-sieve \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd -g 5000 vmail \
 && useradd -m -u 5000 -g vmail -d /srv/mail vmail \
 && mkdir -p /srv/mail/test/Maildir /srv/mail/test/sieve \
 && chown -R vmail:vmail /srv/mail

COPY dovecot.conf users /etc/dovecot/

CMD ["/usr/sbin/dovecot", "-F"]
