-- 0017_operator_settings.up.sql
--
-- What the admin app sets over the operator file, applied without a restart: one row per setting,
-- its value as the API shows it. The system mailbox's password is sealed with the secrets keyset,
-- bound to its row, and never kept in the value.
--
-- The browser setup of a new install: how far it got, and the hash of the one-time code that
-- opens it. One row, made at the server's first start on this schema: an install that already has
-- people starts with setup done.
--
-- When each key of the secrets keyset was first seen, since the keyset itself keeps no dates.
--
-- The activity log names a settings change after its setting, as the API does: settings.signIn.

CREATE TABLE operator_settings (
    key        TEXT PRIMARY KEY CHECK (key IN ('signIn', 'addAccount', 'assistants', 'mailServers', 'webmail', 'systemMail', 'adminHosts')),
    value      JSONB NOT NULL,
    sealed     BYTEA,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT operator_settings_sealed_key CHECK (sealed IS NULL OR key = 'systemMail')
);

CREATE TABLE setup_state (
    id          SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    step        TEXT NOT NULL CHECK (step IN ('code', 'server', 'administrator', 'signin', 'hosts', 'brand', 'done')),
    -- The mail server chosen at the server step.
    server      TEXT CHECK (server IN ('bundled', 'existing')),
    code_hash   BYTEA,
    finished_at TIMESTAMPTZ,
    CONSTRAINT setup_state_finished CHECK ((step = 'done') = (finished_at IS NOT NULL))
);

CREATE TABLE keyset_keys (
    id         BIGINT PRIMARY KEY CHECK (id BETWEEN 0 AND 4294967295),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE admin_activity DROP CONSTRAINT admin_activity_action_check;
ALTER TABLE admin_activity ADD CONSTRAINT admin_activity_action_check CHECK (action ~ '^[a-z_]+\.[a-zA-Z_0-9]+$');
