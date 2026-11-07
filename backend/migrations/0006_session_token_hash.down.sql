-- 0006_session_token_hash.down.sql
--
-- A hash can't be turned back into its token, so going down signs everyone out.

DELETE FROM sessions;
ALTER TABLE sessions RENAME COLUMN token_hash TO token;
