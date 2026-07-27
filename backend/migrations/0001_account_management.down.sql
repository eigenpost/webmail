-- 0001_account_management.down.sql
--
-- Reverses 0001_account_management.up.sql in strict reverse-dependency
-- order.

DROP TABLE IF EXISTS recovery_action_records;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS two_factor_recovery_codes;
DROP TABLE IF EXISTS two_factor_credentials;

ALTER TABLE IF EXISTS users DROP CONSTRAINT IF EXISTS users_primary_account_id_fkey;

DROP TABLE IF EXISTS mail_accounts;
DROP TABLE IF EXISTS users;
