-- 0028_calendar_links.up.sql
--
-- Calendar accounts a person links without mail (iCloud with an app password, Fastmail, Nextcloud...).
-- Events stay on those servers; this keeps only where the server is and how to sign in, the password
-- sealed like mail passwords. A refused password marks the link until a working one is entered.

CREATE TABLE calendar_links (
    id                 UUID PRIMARY KEY,
    user_id            UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    address            TEXT NOT NULL CHECK (char_length(address) BETWEEN 1 AND 320),
    url                TEXT NOT NULL CHECK (char_length(url) BETWEEN 1 AND 2048),
    username           TEXT NOT NULL CHECK (char_length(username) BETWEEN 1 AND 320),
    password_encrypted BYTEA NOT NULL,
    status             TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok', 'needs_password')),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- The same calendar account can't be linked twice by one person.
    UNIQUE (user_id, url, username)
);
