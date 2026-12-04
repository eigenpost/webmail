-- 0026_dkim_keys.up.sql
--
-- What Imapio remembers of the bundled mail server's DKIM keys, which the server keeps no dates for:
-- when Imapio made a key, so a domain check from before then isn't taken to have seen its DNS
-- record, and when a key that stopped signing is to be removed. Only keys Imapio made or retired have
-- a row; a removed domain's rows go with it.

CREATE TABLE dkim_keys (
    domain    TEXT NOT NULL CHECK (domain = lower(domain) AND domain <> ''),
    selector  TEXT NOT NULL CHECK (selector <> ''),
    added_at  TIMESTAMPTZ,
    remove_at TIMESTAMPTZ,
    PRIMARY KEY (domain, selector)
);

CREATE INDEX dkim_keys_remove_at ON dkim_keys (remove_at) WHERE remove_at IS NOT NULL;
