package config

import "errors"

// ErrSieveNotConfigured reports that an account has no Sieve settings: a
// normal, expected state (data-model.md "SieveConfig" validation note), not a
// failure. cmd/server/main.go's Sieve resolver returns it, and the REST layer
// checks it with errors.Is to answer 404 sieve_not_configured without ever
// attempting a ManageSieve connection.
var ErrSieveNotConfigured = errors.New("config: no Sieve configuration for this account")

// ErrSMTPNotConfigured reports that an account has no outgoing server.
// cmd/server/main.go's SMTP resolver returns it, and the send handler maps it
// to 409 smtp_not_configured without attempting a connection (specs/016 R7).
var ErrSMTPNotConfigured = errors.New("config: no SMTP configuration for this account")
