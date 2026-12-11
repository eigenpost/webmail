-- 0033_invitation_sender.down.sql
--
-- The invitation sender is lost, its password and its place in the value, which the older server
-- would refuse; invitations come from the system mail sender again.

UPDATE operator_settings SET value = value - 'invitations' WHERE key = 'systemMail';
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_invitations_sealed_key;
ALTER TABLE operator_settings DROP COLUMN invitations_sealed;
