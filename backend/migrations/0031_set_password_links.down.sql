DELETE FROM account_links WHERE kind = 'set_password';
ALTER TABLE account_links DROP CONSTRAINT account_links_kind_check;
ALTER TABLE account_links ADD CONSTRAINT account_links_kind_check
    CHECK (kind IN ('reset', 'confirm_recovery', 'invitation'));
