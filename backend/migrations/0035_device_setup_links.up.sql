-- 0035_device_setup_links.up.sql
--
-- Links that set up an iPhone, iPad or Mac: each hands over one configuration profile the mail server
-- built around a new app password. Only a SHA-256 of each token is kept, so reading the database opens
-- no link, and the profile, which holds the app password, is sealed with the secrets keyset. A row lives
-- only until its link closes, ten minutes after it was made; app_password_id names the app password to
-- remove then if it was never used. domain names the downloaded file.

CREATE TABLE device_setup_links (
    token_hash        BYTEA PRIMARY KEY,
    user_id           UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    account_id        UUID NOT NULL REFERENCES mail_accounts (id) ON DELETE CASCADE,
    app_password_id   BIGINT NOT NULL,
    profile_encrypted BYTEA NOT NULL,
    domain            TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL,
    first_download_at TIMESTAMPTZ
);

-- The closing round's question every minute: which links are past their time.
CREATE INDEX device_setup_links_created_at_idx ON device_setup_links (created_at);
