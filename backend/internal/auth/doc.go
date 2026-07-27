// Package auth implements feature 003 (Account Management)'s Service --
// real per-person login (mailbox credentials, not an app password),
// multi-account management, credential-staleness recovery, TOTP two-factor
// authentication, and administrator-assisted 2FA recovery -- backed by a
// pgx/PostgreSQL Store (see contracts/auth-engine.go.md for the
// authoritative interface contract).
package auth
