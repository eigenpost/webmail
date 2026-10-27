-- 0005_signatures.down.sql

ALTER TABLE mail_accounts
    DROP COLUMN new_signature_id,
    DROP COLUMN reply_signature_id;

DROP TABLE signatures;
