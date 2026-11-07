// Package api implements Imapio's structured RPC/REST contract between the
// React frontend and the Go backend.
//
// NewImapHandlers exposes internal/imap's Engine as the three folders/
// messages/body-part endpoints documented in contracts/rest-api.md, and
// smtp_handlers.go exposes internal/smtp's Sender as the compose-and-send
// endpoint documented in contracts/rest-api.md's Amendment.
//
// sieve_handlers.go exposes internal/sieve's Manager as the five Sieve
// filter management endpoints (list/get/put/delete/activate scripts under
// /api/v1/accounts/{accountID}/sieve/scripts) documented in
// contracts/rest-api.md's Sieve Amendment.
//
// auth_handlers.go, accounts_handlers.go, twofactor_handlers.go, and
// admin_handlers.go expose internal/auth's Service as feature 003 (Account
// Management)'s REST surface -- login/logout/session, account CRUD and
// credential updates, TOTP two-factor enrollment/verification/recovery, and
// administrator-assisted 2FA recovery -- documented in
// contracts/auth-api.md; auth_middleware.go's RequireAccessToken/
// RequireAccountOwnership gate every other handler set in this package
// (and this file's own IMAP/SMTP/Sieve handlers) behind a valid session and
// per-account ownership.
package api
