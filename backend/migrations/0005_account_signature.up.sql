-- 0005_account_signature.up.sql
--
-- Spec 021 (rich compose), research.md R7: one signature per mail account
-- of an Imapio user, as HTML. NULL when there is none. The backend stores
-- it as sent (at most 10,000 code points); the frontend's editor schema is
-- its only renderer.

ALTER TABLE mail_accounts ADD COLUMN signature_html TEXT;
