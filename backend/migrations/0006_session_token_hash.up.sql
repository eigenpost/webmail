-- 0006_session_token_hash.up.sql
--
-- A database read must not hand out live sessions: only a SHA-256 of each
-- session token is stored. The tokens are 256-bit random values, so a plain
-- hash is enough. Existing rows are hashed in place, so nobody is signed out.

ALTER TABLE sessions RENAME COLUMN token TO token_hash;
UPDATE sessions SET token_hash = encode(sha256(convert_to(token_hash, 'UTF8')), 'hex');
