-- 0011_scheduled_sends
--
-- Scheduled send: the message itself waits in the account's Scheduled folder on the mail
-- server. A row here only says which message to send, when, and how far it got, so the
-- database never holds a subject, body or address.

CREATE TABLE scheduled_sends (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    account_id          UUID NOT NULL REFERENCES mail_accounts (id) ON DELETE CASCADE,
    folder              TEXT NOT NULL,
    uid_validity        BIGINT NOT NULL,
    uid                 BIGINT NOT NULL,
    send_at             TIMESTAMPTZ NOT NULL,
    state               TEXT NOT NULL DEFAULT 'waiting'
                        CHECK (state IN ('waiting', 'sending', 'failed', 'sent')),
    -- Why a failed row didn't go out; set exactly when the row has failed.
    failure             TEXT
                        CHECK (failure IN ('rejected', 'auth', 'unreachable', 'uncertain')),
    attempts            INT NOT NULL DEFAULT 0,
    -- When the scheduler may next pick the row up: send_at at first, later after a retry's
    -- backoff.
    next_attempt_at     TIMESTAMPTZ NOT NULL,
    -- When a scheduler took the row. A sending row claimed long ago means a crash mid-send,
    -- and it is never retried blindly.
    claimed_at          TIMESTAMPTZ,
    -- The message this one replies to or forwards, marked once it has gone out.
    origin_folder       TEXT,
    origin_uid          BIGINT,
    origin_uid_validity BIGINT,
    origin_kind         TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (account_id, uid_validity, uid),
    CHECK ((state = 'failed') = (failure IS NOT NULL))
);

-- The scheduler's question every few seconds: which waiting rows are due.
CREATE INDEX scheduled_sends_state_next_attempt_idx ON scheduled_sends (state, next_attempt_at);
