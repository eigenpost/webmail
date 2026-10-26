-- 0004_user_preferences.up.sql
--
-- Spec 020 (settings and preferences), data-model.md: one JSON document of
-- display choices per Imapio User, not per mail account. Known fields are
-- validated by the backend before they are written; unknown fields are kept
-- as sent. The backend keeps the document at most 4 KiB.

CREATE TABLE user_preferences (
    user_id    UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    prefs      JSONB NOT NULL DEFAULT '{}',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
