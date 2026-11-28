-- 0002_sign_in_address.up.sql
--
-- A user is found by the address they sign in with. Nullable because
-- users created before this column existed have none until their next
-- sign-in records it. Stored lower-cased by the caller. A unique index allows any number of NULLs, so unset rows never
-- clash.

ALTER TABLE users ADD COLUMN sign_in_address TEXT;

CREATE UNIQUE INDEX users_sign_in_address_key ON users (sign_in_address);
