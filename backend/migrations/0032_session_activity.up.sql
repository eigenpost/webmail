-- 0032_session_activity.up.sql
--
-- What is signed in now: each session gets an opaque id to end it by, which is
-- neither the token nor its hash, so a list handed to the browser never carries
-- anything that opens a session. last_active_at and last_address follow the
-- session's requests, written at most once a minute; user_agent is the one it
-- signed in with. Sessions already open take their address and user agent from
-- the sign-in that started them.

ALTER TABLE sessions
    ADD COLUMN id             TEXT NOT NULL DEFAULT encode(gen_random_bytes(16), 'hex'),
    ADD COLUMN last_active_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ADD COLUMN last_address   TEXT NOT NULL DEFAULT '' CHECK (char_length(last_address) <= 64),
    ADD COLUMN user_agent     TEXT NOT NULL DEFAULT '' CHECK (char_length(user_agent) <= 512);

UPDATE sessions SET last_active_at = created_at;

UPDATE sessions s
SET last_address = si.client_address, user_agent = si.user_agent
FROM sign_ins si
WHERE si.session_token_hash = s.token_hash AND si.result = 'ok';

CREATE UNIQUE INDEX sessions_id_idx ON sessions (id);
