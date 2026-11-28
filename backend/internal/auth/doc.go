// Package auth implements the account-management Service --
// real per-person login (mailbox credentials, not an app password),
// multi-account management, credential-staleness recovery, TOTP two-factor
// authentication, and administrator-assisted 2FA recovery -- backed by a
// pgx/PostgreSQL Store. The Service interface in service.go is the
// contract internal/api consumes.
package auth
