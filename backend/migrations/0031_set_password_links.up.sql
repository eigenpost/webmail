-- 0031_set_password_links.up.sql
--
-- A fourth kind of link: an administrator sends a mailbox's owner a link to
-- choose its password. address is the mailbox, recovery_address where the link
-- went, created_by the administrator; there is no user, since the owner may
-- never have signed in here.

ALTER TABLE account_links DROP CONSTRAINT account_links_kind_check;
ALTER TABLE account_links ADD CONSTRAINT account_links_kind_check
    CHECK (kind IN ('reset', 'confirm_recovery', 'invitation', 'set_password'));
