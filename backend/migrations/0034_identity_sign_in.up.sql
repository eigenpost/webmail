-- 0034_identity_sign_in.up.sql
--
-- Mailboxes on the bundled mail server can sign in with tokens from its identity service instead of a
-- stored password: sign-in kind 'eigenpost'. Such a row keeps the session's refresh token, sealed with
-- the secrets keyset like the passwords, and the session's id, which ends the session at the service; it
-- keeps no password for any protocol. Its ManageSieve settings may stay: the bundled server's own
-- ManageSieve signs in with the same tokens. Existing rows are unchanged.

ALTER TABLE mail_accounts
    ADD COLUMN identity_refresh_encrypted BYTEA,
    ADD COLUMN identity_session_id TEXT;

ALTER TABLE mail_accounts
    DROP CONSTRAINT mail_accounts_sign_in_kind_check,
    ADD CONSTRAINT mail_accounts_sign_in_kind_check
        CHECK (sign_in_kind IN ('password', 'eigenpost', 'google', 'microsoft'));

-- Each row is still whole: a password account has its IMAP password and no token; an 'eigenpost' account
-- its session and no password; a provider account its grant and no password, token or Sieve server.
ALTER TABLE mail_accounts
    DROP CONSTRAINT mail_accounts_sign_in_whole,
    ADD CONSTRAINT mail_accounts_sign_in_whole CHECK (
        (sign_in_kind = 'password'
            AND imap_secret_encrypted IS NOT NULL
            AND provider_grant_encrypted IS NULL
            AND identity_refresh_encrypted IS NULL
            AND identity_session_id IS NULL)
        OR
        (sign_in_kind = 'eigenpost'
            AND identity_refresh_encrypted IS NOT NULL
            AND identity_session_id IS NOT NULL
            AND provider_grant_encrypted IS NULL
            AND imap_secret_encrypted IS NULL
            AND smtp_secret_encrypted IS NULL
            AND sieve_secret_encrypted IS NULL)
        OR
        (sign_in_kind IN ('google', 'microsoft')
            AND provider_grant_encrypted IS NOT NULL
            AND identity_refresh_encrypted IS NULL
            AND identity_session_id IS NULL
            AND imap_secret_encrypted IS NULL
            AND smtp_secret_encrypted IS NULL
            AND sieve_secret_encrypted IS NULL
            AND sieve_host IS NULL
            AND sieve_port IS NULL
            AND sieve_tls_mode IS NULL
            AND sieve_username IS NULL)
    );
