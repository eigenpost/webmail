-- 0026_dkim_keys.down.sql
--
-- Keys waiting to be removed stay on the mail server until removed by hand.

DROP TABLE dkim_keys;
