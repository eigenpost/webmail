-- 0005_signatures.up.sql
--
-- Spec 021 (rich compose), research.md R7: a User's named signatures, and
-- per mail account the default for new messages and for replies/forwards.
-- The HTML (pictures as data: URLs inside it) is stored as sent, at most
-- 512 KiB; the frontend's editor schema is its only renderer.

CREATE TABLE signatures (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    html       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX signatures_user_id_idx ON signatures (user_id, created_at);

ALTER TABLE mail_accounts
    ADD COLUMN new_signature_id   UUID REFERENCES signatures(id) ON DELETE SET NULL,
    ADD COLUMN reply_signature_id UUID REFERENCES signatures(id) ON DELETE SET NULL;
