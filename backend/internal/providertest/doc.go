// Package providertest runs Eigenpost's mail features end to end against real
// mail providers (Gmail, Stalwart, ...) instead of the in-process fakes and
// local Greenmail used everywhere else.
//
// The tests are behind the `provider` build tag and read credentials from
// EIGENPOST_PROVIDER_* environment variables, so `go test ./...` never touches a
// real mailbox. Run them with `make test-providers`, which loads
// backend/.env.providers (gitignored; copy backend/providers.env.example).
//
// Every message a run creates carries a unique tag in its subject and is
// deleted again at the end of the run, so the suite can be repeated against
// the same mailboxes.
package providertest
