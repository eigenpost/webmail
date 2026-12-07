-- 0025_sign_ins.up.sql
--
-- Each sign-in to Imapio of an address that belongs to a user, so people can see where their account was
-- used and end sessions they don't recognise. Kept 30 days by the server's daily pruning. Attempts for
-- addresses that belong to no one aren't kept. The sign-in that started a session keeps the session's
-- SHA-256, as the sessions table does, so the list can mark the one in use without the database holding a
-- live token.

CREATE TABLE sign_ins (
    id                 BIGSERIAL PRIMARY KEY,
    user_id            UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    client_address     TEXT NOT NULL DEFAULT '' CHECK (char_length(client_address) <= 64),
    user_agent         TEXT NOT NULL DEFAULT '' CHECK (char_length(user_agent) <= 512),
    result             TEXT NOT NULL CHECK (result IN ('ok', 'wrong_password', 'two_factor_failed')),
    -- Set only for an 'ok' sign-in.
    session_token_hash TEXT
);

-- A person's list is read newest first; the prune looks only at the time.
CREATE INDEX sign_ins_user_id_at_idx ON sign_ins (user_id, at DESC);
CREATE INDEX sign_ins_at_idx ON sign_ins (at);
