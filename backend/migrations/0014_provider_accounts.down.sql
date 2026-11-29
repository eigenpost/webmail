-- 0014_provider_accounts.down.sql
--
-- Refuses while any account signs in through a provider: those rows have no password, so going back
-- would have to delete them, and people would lose their accounts without a word.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM mail_accounts WHERE sign_in_kind <> 'password') THEN
        RAISE EXCEPTION 'mail accounts sign in through Google or Microsoft; remove them before going back past migration 14';
    END IF;
END
$$;

ALTER TABLE mail_accounts
    DROP CONSTRAINT mail_accounts_sign_in_whole,
    ALTER COLUMN imap_secret_encrypted SET NOT NULL,
    DROP COLUMN provider_grant_renewed_at,
    DROP COLUMN provider_grant_encrypted,
    DROP COLUMN sign_in_kind;
