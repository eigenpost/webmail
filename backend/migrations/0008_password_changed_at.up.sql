-- 0008_password_changed_at.up.sql
--
-- When the password was last changed through Imapio, shown in Settings. Null means no
-- record of it, including changes made directly on the mail server.

ALTER TABLE users ADD COLUMN password_changed_at TIMESTAMPTZ;
