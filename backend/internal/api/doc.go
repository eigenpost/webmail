// Package api implements Eigenpost's structured RPC/REST contract between the
// React frontend and the Go backend.
//
// NewImapHandlers exposes internal/imap's Engine as the three folders/
// messages/body-part endpoints documented in docs/api/messages.md and
// docs/api/folders-and-search.md, and smtp_handlers.go exposes
// internal/smtp's Sender as the compose-and-send endpoint documented in
// docs/api/compose-and-drafts.md#send.
//
// sieve_handlers.go exposes internal/sieve's Manager as the five Sieve
// filter management endpoints (list/get/put/delete/activate scripts under
// /api/v1/accounts/{accountID}/sieve/scripts) documented in
// docs/api/filters-and-auto-reply.md#sieve-scripts.
//
// auth_handlers.go, accounts_handlers.go, twofactor_handlers.go, and
// admin_handlers.go expose internal/auth's Service as the account
// management REST surface -- login/logout/session, account CRUD and
// credential updates, TOTP two-factor enrollment/verification/recovery, and
// administrator-assisted 2FA recovery -- documented in
// docs/api/accounts.md; auth_middleware.go's RequireAccessToken/
// RequireAccountOwnership gate every other handler set in this package
// (and this file's own IMAP/SMTP/Sieve handlers) behind a valid session and
// per-account ownership.
package api
