-- 0023_settings_access_keys.down.sql
--
-- Stored outside-service and access rules are dropped: the older check can't hold them.

DELETE FROM operator_settings WHERE key IN ('externalAccounts', 'access');
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'webmail', 'systemMail', 'adminHosts'
));
