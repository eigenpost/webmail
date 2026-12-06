-- 0018_imports.up.sql
--
-- Moving mailboxes in from another IMAP server. Each folder copied in full is recorded per mailbox with
-- the source's UIDVALIDITY and the last UID copied, so the next run copies only later mail. A mailbox
-- the import created without a password Imapio holds keeps the random password it was given, sealed with
-- the secrets keyset and bound to its row, so a later run can sign in; it is never shown. Contacts read
-- from the source wait here, per address, until their owner next opens the address book Imapio keeps.

CREATE TABLE import_folders (
    address      TEXT NOT NULL,
    folder       TEXT NOT NULL,
    uid_validity BIGINT NOT NULL CHECK (uid_validity BETWEEN 0 AND 4294967295),
    last_uid     BIGINT NOT NULL CHECK (last_uid BETWEEN 0 AND 4294967295),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (address, folder)
);

CREATE TABLE import_mailboxes (
    address            TEXT PRIMARY KEY,
    password_sealed    BYTEA,
    contacts_copied_at TIMESTAMPTZ,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE import_contacts (
    address TEXT NOT NULL,
    id      TEXT NOT NULL,
    vcard   TEXT NOT NULL,
    PRIMARY KEY (address, id)
);
