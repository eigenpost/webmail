-- 0012_assistants
--
-- Assistant connections: a credential an AI assistant uses to read a person's mail and write
-- drafts, limited to the accounts granted. The secret itself is never stored, only its SHA-256,
-- and no table here holds a subject, body or address from the mail.

CREATE TABLE assistant_connections (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    permission   TEXT NOT NULL CHECK (permission IN ('read', 'draft')),
    secret_hash  BYTEA NOT NULL UNIQUE,
    origin       TEXT NOT NULL CHECK (origin IN ('secret', 'sign_in')),
    -- The web assistant's client id, for a connection made by signing in from one.
    client_id    TEXT CHECK (origin = 'sign_in' OR client_id IS NULL),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    -- Set once and never cleared: a revoked connection stays listed until deleted.
    revoked_at   TIMESTAMPTZ
);

CREATE INDEX assistant_connections_user_id_idx ON assistant_connections (user_id);

-- Which of the person's accounts a connection may use. That each is the same person's
-- account is checked when the grants are written.
CREATE TABLE assistant_connection_accounts (
    connection_id UUID NOT NULL REFERENCES assistant_connections (id) ON DELETE CASCADE,
    account_id    UUID NOT NULL REFERENCES mail_accounts (id) ON DELETE CASCADE,
    PRIMARY KEY (connection_id, account_id)
);

CREATE INDEX assistant_connection_accounts_account_id_idx ON assistant_connection_accounts (account_id);

-- What each connection did, without mail content. Pruned to the operator's keep setting.
CREATE TABLE assistant_activity (
    id            BIGSERIAL PRIMARY KEY,
    connection_id UUID NOT NULL REFERENCES assistant_connections (id) ON DELETE CASCADE,
    at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    tool          TEXT NOT NULL,
    -- Not a foreign key: the entry outlives a removed account, shown without it.
    account_id    UUID,
    folder        TEXT,
    count         INT,
    draft_uid     BIGINT,
    outcome       TEXT NOT NULL CHECK (outcome IN ('ok', 'refused', 'failed')),
    reason        TEXT
);

-- Settings pages a connection's activity newest first by id; the prune looks only at the time.
CREATE INDEX assistant_activity_connection_id_idx ON assistant_activity (connection_id, id DESC);
CREATE INDEX assistant_activity_at_idx ON assistant_activity (at);

-- The drafts a connection wrote, so it may change only those and the app can say who wrote
-- them. Any edit in the app saves a new UID, so a row whose UID is gone is no longer the
-- assistant's draft.
CREATE TABLE assistant_drafts (
    connection_id UUID NOT NULL REFERENCES assistant_connections (id) ON DELETE CASCADE,
    account_id    UUID NOT NULL REFERENCES mail_accounts (id) ON DELETE CASCADE,
    folder        TEXT NOT NULL,
    uid_validity  BIGINT NOT NULL,
    uid           BIGINT NOT NULL,
    message_id    TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (account_id, folder, uid_validity, uid)
);

CREATE INDEX assistant_drafts_connection_id_idx ON assistant_drafts (connection_id);
