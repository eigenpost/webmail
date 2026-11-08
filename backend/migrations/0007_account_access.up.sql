-- 0007_account_access.up.sql
--
-- Recovery addresses and the one-use links Imapio mails out: password resets,
-- recovery address confirmations and invitations. Passwords stay on the mail
-- server. A link is stored only as a SHA-256 of its 256-bit random token, so
-- reading the database gives nobody a working link.

-- A row exists only for a confirmed address. One waiting for confirmation
-- lives in its link, so the old one keeps working until then.
CREATE TABLE recovery_addresses (
    user_id      UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    address      TEXT NOT NULL,
    confirmed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE account_links (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash       TEXT NOT NULL UNIQUE,
    kind             TEXT NOT NULL CHECK (kind IN ('reset', 'confirm_recovery', 'invitation')),
    -- Reset and confirmation: whose. Invitations have no user yet.
    user_id          UUID REFERENCES users(id) ON DELETE CASCADE,
    -- Confirmation: the new recovery address. Invitation: the new mailbox.
    address          TEXT,
    recovery_address TEXT,
    created_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    expires_at       TIMESTAMPTZ NOT NULL,
    used_at          TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (user_id IS NOT NULL OR address IS NOT NULL)
);

CREATE INDEX account_links_user ON account_links (user_id, kind);
CREATE INDEX account_links_address ON account_links (address, kind);
