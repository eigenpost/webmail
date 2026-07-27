-- 0001_account_management.up.sql
--
-- Schema for feature 003 (Account Management: Multi-Tenant Login &
-- Multi-Account), per specs/003-account-management/data-model.md. Applied
-- with golang-migrate (external CLI tool, quickstart.md Prerequisites) --
-- this file is plain, hand-written, auditable SQL, no ORM migration DSL
-- (research.md §2).
--
-- None of these tables store mail content (folders/messages/scripts) --
-- that remains the mail server's sole source of truth, unchanged by this
-- feature (Constitution Principle II).

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- users: one distinct logged-in identity (data-model.md "User").
--
-- primary_account_id is nullable at the schema level (and its FK to
-- mail_accounts is added below, after mail_accounts exists) purely to break
-- the users <-> mail_accounts circular reference; application code
-- (internal/auth/postgres_store.go) always inserts the User row, then the
-- primary Mail Account row, then sets primary_account_id, all inside one
-- transaction, so a fully-created User row is never actually left with a
-- null primary_account_id in practice (data-model.md's atomicity note).
CREATE TABLE users (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    primary_account_id UUID,
    is_administrator   BOOLEAN NOT NULL DEFAULT false,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- mail_accounts: one configured IMAP/SMTP/Sieve connection profile
-- (data-model.md "Mail Account"). IMAP fields are mandatory; SMTP/Sieve
-- fields are optional (nullable), mirroring feature 002's "not every
-- account configuration needs every protocol wired" reality.
CREATE TABLE mail_accounts (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    is_primary             BOOLEAN NOT NULL DEFAULT false,

    imap_host              TEXT NOT NULL,
    imap_port              INTEGER NOT NULL,
    imap_tls_mode          TEXT NOT NULL CHECK (imap_tls_mode IN ('tls', 'starttls', 'none')),
    imap_username          TEXT NOT NULL,
    imap_secret_encrypted  BYTEA NOT NULL,

    smtp_host              TEXT,
    smtp_port              INTEGER,
    smtp_tls_mode          TEXT CHECK (smtp_tls_mode IN ('tls', 'starttls', 'none')),
    smtp_username           TEXT,
    smtp_secret_encrypted  BYTEA,

    sieve_host             TEXT,
    sieve_port             INTEGER,
    sieve_tls_mode         TEXT CHECK (sieve_tls_mode IN ('tls', 'starttls', 'none')),
    sieve_username         TEXT,
    sieve_secret_encrypted BYTEA,

    credential_status      TEXT NOT NULL DEFAULT 'ok' CHECK (credential_status IN ('ok', 'needs_update')),

    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- A person can't configure the exact same mailbox twice (data-model.md
    -- validation rules); NOT globally unique across different Users
    -- (shared-mailbox case, research.md §6).
    CONSTRAINT mail_accounts_owner_host_username_unique
        UNIQUE (owner_user_id, imap_host, imap_username)
);

-- Exactly one is_primary = true row per owner_user_id (data-model.md
-- cross-entity invariant), enforced as a partial unique index rather than a
-- plain UNIQUE constraint since is_primary = false rows are unrestricted.
CREATE UNIQUE INDEX mail_accounts_one_primary_per_owner
    ON mail_accounts (owner_user_id)
    WHERE is_primary;

-- Now that mail_accounts exists, wire up users.primary_account_id's FK
-- (breaking the circular-reference ordering problem noted above).
ALTER TABLE users
    ADD CONSTRAINT users_primary_account_id_fkey
        FOREIGN KEY (primary_account_id) REFERENCES mail_accounts(id);

-- two_factor_credentials: present only while a User has 2FA enabled
-- (data-model.md "Two-Factor Credential"). One-to-one with users via
-- user_id as primary key.
CREATE TABLE two_factor_credentials (
    user_id                  UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    totp_secret_encrypted    BYTEA,
    pending_secret_encrypted BYTEA,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- two_factor_recovery_codes: child table holding RecoveryCodeHashes
-- (data-model.md's "or a child table, implementation detail" — chosen here
-- for per-code single-use tracking). Salted hashes only -- these are only
-- ever verified, never recovered in plaintext (research.md §5).
CREATE TABLE two_factor_recovery_codes (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash    BYTEA NOT NULL,
    consumed     BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX two_factor_recovery_codes_user_id_idx
    ON two_factor_recovery_codes (user_id);

-- sessions: a bounded-lifetime authenticated login session
-- (data-model.md "Session"). Token is the opaque, random primary key --
-- never logged (research.md §4).
CREATE TABLE sessions (
    token      TEXT PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- recovery_action_records: write-only audit trail for an administrator's
-- recovery action on another User's account (data-model.md "Recovery
-- Action Record", FR-020). No update/delete path from application code.
CREATE TABLE recovery_action_records (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    administrator_user_id  UUID NOT NULL REFERENCES users(id),
    affected_user_id       UUID NOT NULL REFERENCES users(id),
    action                 TEXT NOT NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX recovery_action_records_administrator_user_id_idx
    ON recovery_action_records (administrator_user_id);
CREATE INDEX recovery_action_records_affected_user_id_idx
    ON recovery_action_records (affected_user_id);
