// Package api implements Imapio's structured RPC/REST contract between the
// React frontend and the Go backend.
//
// NewImapHandlers exposes internal/imap's Engine as the three folders/
// messages/body-part endpoints documented in contracts/rest-api.md, and
// smtp_handlers.go exposes internal/smtp's Sender as the compose-and-send
// endpoint documented in contracts/rest-api.md's Amendment.
package api
