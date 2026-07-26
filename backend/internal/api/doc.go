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
package api
