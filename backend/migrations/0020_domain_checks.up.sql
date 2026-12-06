-- 0020_domain_checks.up.sql
--
-- The last DNS check of each domain on the bundled mail server, so a restart or a deploy still
-- shows it instead of every page waiting on a new one. The checks are kept as the mail server
-- answered them; a removed domain's row goes with it.

CREATE TABLE domain_checks (
    domain     TEXT PRIMARY KEY CHECK (domain = lower(domain) AND domain <> ''),
    checks     JSONB NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL
);
