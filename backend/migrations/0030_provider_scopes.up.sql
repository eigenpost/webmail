-- 0030_provider_scopes.up.sql
--
-- The scopes a provider account's grant holds, space-separated, so calendar access is known without asking
-- the provider. NULL for grants stored before this was kept: they hold mail access only.

ALTER TABLE mail_accounts ADD COLUMN provider_scopes TEXT;
