-- 0003_trusted_senders.up.sql
--
-- Spec 017 (safe HTML mail), data-model.md: senders whose mail a User has
-- chosen to show with remote content loaded. Per Imapio User, not per mail
-- account. Addresses are stored lower-cased by the caller; adding one twice
-- is a no-op through the primary key.

CREATE TABLE trusted_senders (
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address    TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, address)
);
