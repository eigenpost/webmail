-- 0033_invitation_sender.up.sql
--
-- The system mail setting gains a second sender, for invitation mail only, with a password of its
-- own: sealed with the secrets keyset like the first, bound to the same row, never kept in the value.

ALTER TABLE operator_settings ADD COLUMN invitations_sealed BYTEA;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_invitations_sealed_key
    CHECK (invitations_sealed IS NULL OR key = 'systemMail');
