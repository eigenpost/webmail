// Package sieve is the Go ManageSieve (RFC 5804) filter-management engine
// (replacement for the legacy PHP MailSo\Sieve client), sibling to
// backend/internal/imap and backend/internal/smtp. See the Manager
// interface in manager.go for the intended capability and
// contracts/sieve-engine.go.md for the authoritative interface contract.
//
// Client (scripts.go) is the concrete Manager implementation, backed by a
// hand-rolled RFC 5804 client (client.go) that lists, fetches, uploads,
// deletes, and (de)activates scripts live against the account's ManageSieve
// server on every call — no script content or connection state is cached
// or persisted locally.
package sieve
