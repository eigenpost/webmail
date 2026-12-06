# Contacts

The signed-in person's address book. It is kept on their mail server when the server offers one (CardDAV), else in
Eigenpost's database. Every route needs the access token and acts on the caller's own address book only.

## Where contacts are kept

`GET /api/v1/contacts/source` → `200 {"kind": "server" | "imapio", "available": true}`, or with `"available": false`
a `reason` naming why (`server_unreachable`). `imapio` (Eigenpost's own address book) is a stored name, kept
from before the rename.

## List and search

`GET /api/v1/contacts?q=` →

```json
{"contacts": [{"id": "…", "name": "Alice Doe", "addresses": ["alice@example.org"], "note": ""}]}
```

Sorted by name. `q` matches any part of the name or an address, ignoring case.

**Errors**: `502 contacts_unavailable` when the server's address book can't be reached.

## Add

`POST /api/v1/contacts` with `{"name", "addresses", "note"}` → `201` with the contact.

- Addresses are normalised and repeats dropped; at least one is required. The name is at most 200 characters, the
  note at most 2,000.
- `400 invalid_request` without an address, with an address that isn't one, or with a name or note too long.
- `409 contact_exists` with `{"id"}` when an address is already saved.
- `409 too_many_contacts` at 10,000 contacts.

## Change

`PUT /api/v1/contacts/{id}` with the same body → `200`. The card's other fields (those Eigenpost doesn't edit) are kept.
`404 not_found` when it is gone; `409 contact_exists` when another contact has one of the addresses.

## Remove

`DELETE /api/v1/contacts/{id}` → `204`, also when it was already gone.

## Import

`POST /api/v1/contacts/import`, body `text/vcard` → `200 {"added": n, "skipped": n}`. Cards without an address, or
whose addresses are all saved, are skipped. Over 5,000 cards or 5 MB is `413 too_large`; a file that isn't vCard is
`400 invalid_request`.

## Export

`GET /api/v1/contacts/export` → every contact as `text/vcard`, with
`Content-Disposition: attachment; filename="contacts.vcf"`.

## Test vectors: suggestions

Compose suggests addresses from contacts first, then from the account's
[correspondents](compose-and-drafts.md#address-suggestions), without repeats.

Contacts `Alice Doe <alice@example.org>`; correspondents `alice@example.org`, `alan@example.net` →
`Alice Doe <alice@example.org>`, then `alan@example.net`.
