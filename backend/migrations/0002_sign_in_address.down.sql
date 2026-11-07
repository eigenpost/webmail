-- 0002_sign_in_address.down.sql
--
-- Reverses 0002_sign_in_address.up.sql.

DROP INDEX IF EXISTS users_sign_in_address_key;

ALTER TABLE IF EXISTS users DROP COLUMN IF EXISTS sign_in_address;
