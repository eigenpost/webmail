-- 0032_session_activity.down.sql
--
-- Sessions lose their ids and last activity; nobody is signed out.

DROP INDEX sessions_id_idx;
ALTER TABLE sessions
    DROP COLUMN id,
    DROP COLUMN last_active_at,
    DROP COLUMN last_address,
    DROP COLUMN user_agent;
