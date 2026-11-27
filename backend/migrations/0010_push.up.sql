-- 0010_push
--
-- Web Push: the install's own key pair, the browsers that asked for pushes, where watching
-- each folder left off so a restart doesn't miss mail, and which refused passwords were
-- already announced.

-- One key pair per install. A second row would mean two public keys and devices subscribed
-- to the wrong one, so the table can only ever hold id 1.
CREATE TABLE push_keys (
    id                    SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    public_key            BYTEA NOT NULL,
    private_key_encrypted BYTEA NOT NULL,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A device lives as long as the session it subscribed from: signing out stops its pushes.
CREATE TABLE push_devices (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_id      TEXT NOT NULL REFERENCES sessions (token_hash) ON DELETE CASCADE,
    endpoint        TEXT NOT NULL UNIQUE,
    p256dh          BYTEA NOT NULL,
    auth            BYTEA NOT NULL,
    origin          TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_success_at TIMESTAMPTZ
);

CREATE INDEX push_devices_user_id_idx ON push_devices (user_id);

CREATE TABLE push_folder_state (
    user_id      UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    account_id   UUID NOT NULL REFERENCES mail_accounts (id) ON DELETE CASCADE,
    folder       TEXT NOT NULL,
    uid_validity BIGINT NOT NULL,
    uid_next     BIGINT NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, folder)
);

-- A row exists while an account's refused password has already been announced, so it is
-- announced once and not on every retry.
CREATE TABLE push_reauth_notices (
    account_id UUID PRIMARY KEY REFERENCES mail_accounts (id) ON DELETE CASCADE,
    sent_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
