-- 0014_provider_accounts.up.sql
--
-- Accounts at Google and Microsoft sign in through the provider instead of with a password. Their
-- row keeps the provider's refresh token, sealed with the secrets keyset like the passwords, and no
-- password at all. Hosts, ports and TLS modes are stored as for any account, filled from the
-- provider's fixed settings. Existing rows become password accounts and are otherwise unchanged.

ALTER TABLE mail_accounts
    ADD COLUMN sign_in_kind TEXT NOT NULL DEFAULT 'password'
        CONSTRAINT mail_accounts_sign_in_kind_check CHECK (sign_in_kind IN ('password', 'google', 'microsoft')),
    ADD COLUMN provider_grant_encrypted BYTEA,
    ADD COLUMN provider_grant_renewed_at TIMESTAMPTZ,
    ALTER COLUMN imap_secret_encrypted DROP NOT NULL;

-- Each row is whole: a password account has its IMAP password and no grant; a provider account has
-- its grant and no password for any protocol, and no Sieve server, which the providers don't offer.
ALTER TABLE mail_accounts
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
    );
