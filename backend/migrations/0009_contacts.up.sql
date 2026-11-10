-- 0009_contacts
--
-- Address books Imapio keeps for people whose mail server has none. Each contact is its whole
-- vCard, with its name and addresses alongside for listing and matching.

CREATE TABLE contacts (
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    name       TEXT NOT NULL,
    addresses  TEXT[] NOT NULL,
    vcard      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

CREATE INDEX contacts_addresses_idx ON contacts USING GIN (addresses);
