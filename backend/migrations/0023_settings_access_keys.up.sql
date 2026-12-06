-- 0023_settings_access_keys.up.sql
--
-- The outside services' rules and the access rules are settings like the others, so the table must take
-- their keys; written before they existed, its check refused them and every save of either failed.

ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts'
));
