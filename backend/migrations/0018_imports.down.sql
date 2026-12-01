-- 0018_imports.down.sql
--
-- What imports recorded is lost: the next import reads every folder again, skipping what is already
-- there, and contacts not yet in an address book are gone.

DROP TABLE import_contacts;
DROP TABLE import_mailboxes;
DROP TABLE import_folders;
