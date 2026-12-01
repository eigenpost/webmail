-- 0022_session_handoffs.up.sql
--
-- One-use links that sign an administrator in on another of the server's hosts, such as the admin
-- app's own address at the end of setup, where the first host's session cookie isn't sent. Only a
-- SHA-256 of each token is kept, so reading the database hands out no sign-in. Each is bound to its
-- person and to whether they had two-factor on, works once and only briefly; a used one is deleted.

CREATE TABLE session_handoffs (
    token_hash TEXT PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    two_factor BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX session_handoffs_expires_at_idx ON session_handoffs (expires_at);
