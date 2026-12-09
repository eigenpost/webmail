// Package sieve is the Go ManageSieve (RFC 5804) filter-management engine
// (replacement for the legacy PHP MailSo\Sieve client), sibling to
// backend/internal/imap and backend/internal/smtp. See the Manager
// interface in manager.go for the intended capability.
//
// Client (scripts.go) is a Manager backed by a hand-rolled RFC 5804 client
// (client.go) that lists, fetches, uploads, deletes, and (de)activates
// scripts live against the account's ManageSieve server, connecting for
// every call. Pool (pool.go), the Manager the server uses, runs the same
// commands over one kept connection per account, so a page's several calls
// sign in once. No script content is cached or persisted locally.
package sieve
