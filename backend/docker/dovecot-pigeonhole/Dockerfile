# Minimal disposable Dovecot Pigeonhole (ManageSieve, RFC 5804) server for
# local/CI integration testing of backend/internal/sieve (tasks-sieve.md
# G023, quickstart.md Sieve Amendment §9), sibling to greenmail/mailpit in
# backend/docker-compose.test.yml.
#
# Why a custom Dockerfile instead of a pre-built image: the official
# dovecot/dovecot image ships Dovecot 2.4's new "confined mode" runtime with
# a hardened, near-empty rootfs (no shell utilities beyond /bin/sh, non-
# standard high port numbers for every service including ManageSieve on
# 34190 instead of 4190) that is awkward to reconfigure for a single test
# user without vendoring its whole config-generation toolchain. Third-party
# "dovecot with sieve" images on Docker Hub are unofficial/unmaintained with
# no clear provenance. Debian's own dovecot-core/dovecot-managesieved/
# dovecot-sieve packages are well-documented, use the familiar 2.3.x
# conf.d-style config this Dockerfile ships, and let this image stay small
# and easy to reason about for a disposable test fixture.
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        dovecot-core \
        dovecot-managesieved \
        dovecot-sieve && \
    rm -rf /var/lib/apt/lists/* && \
    groupadd -g 5000 vmail && \
    useradd -m -u 5000 -g vmail -d /srv/mail vmail && \
    mkdir -p /srv/mail/test/Maildir /srv/mail/test/sieve && \
    chown -R vmail:vmail /srv/mail

COPY dovecot.conf /etc/dovecot/dovecot.conf
COPY users /etc/dovecot/users

# 4190 is RFC 5804's registered ManageSieve port (matches
# docker-compose.test.yml's host mapping and quickstart.md's
# IMAPIO_ACCOUNT_TEST_SIEVE_PORT=4190).
EXPOSE 4190

CMD ["/usr/sbin/dovecot", "-F"]
