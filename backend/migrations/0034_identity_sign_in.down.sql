-- 0034_identity_sign_in.down.sql
--
-- Refuses while any account signs in with tokens: those rows have no password, so going back would have
-- to delete them, and people would lose their accounts without a word. Restore the database backup taken
-- before the upgrade instead.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM mail_accounts WHERE sign_in_kind = 'eigenpost') THEN
        RAISE EXCEPTION 'mail accounts sign in with tokens from the bundled server; restore the backup from before migration 34 instead';
    END IF;
END
$$;

ALTER TABLE mail_accounts
    DROP CONSTRAINT mail_accounts_sign_in_whole,
    ADD CONSTRAINT mail_accounts_sign_in_whole CHECK (
        (sign_in_kind = 'password'
            AND imap_secret_encrypted IS NOT NULL
            AND provider_grant_encrypted IS NULL)
        OR
        (sign_in_kind <> 'password'
            AND provider_grant_encrypted IS NOT NULL
            AND imap_secret_encrypted IS NULL
            AND smtp_secret_encrypted IS NULL
            AND sieve_secret_encrypted IS NULL
            AND sieve_host IS NULL
            AND sieve_port IS NULL
            AND sieve_tls_mode IS NULL
            AND sieve_username IS NULL)
    ),
    DROP CONSTRAINT mail_accounts_sign_in_kind_check,
    ADD CONSTRAINT mail_accounts_sign_in_kind_check
        CHECK (sign_in_kind IN ('password', 'google', 'microsoft'));

ALTER TABLE mail_accounts
    DROP COLUMN identity_session_id,
    DROP COLUMN identity_refresh_encrypted;
