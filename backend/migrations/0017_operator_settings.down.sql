-- 0017_operator_settings.down.sql
--
-- The admin app's settings, the setup's progress, the keys' dates and the settings' activity
-- entries are lost; the operator file's settings serve again.

DELETE FROM admin_activity WHERE action !~ '^[a-z_]+\.[a-z_0-9]+$';
ALTER TABLE admin_activity DROP CONSTRAINT admin_activity_action_check;
ALTER TABLE admin_activity ADD CONSTRAINT admin_activity_action_check CHECK (action ~ '^[a-z_]+\.[a-z_0-9]+$');
DROP TABLE keyset_keys;
DROP TABLE setup_state;
DROP TABLE operator_settings;
