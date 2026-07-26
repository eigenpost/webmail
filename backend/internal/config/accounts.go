package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
	"github.com/jimmy-yazji/imapio/backend/internal/sieve"
	"github.com/jimmy-yazji/imapio/backend/internal/smtp"
)

// ResolveAccount is a stopgap AccountID -> imap.SessionConfig resolver, sourced
// purely from environment variables named IMAPIO_ACCOUNT_<ID>_<FIELD>, where
// <ID> is accountID uppercased. It exists solely so backend/cmd/server/main.go
// (tasks.md T020) and quickstart.md's end-to-end checks have a real
// SessionConfig to wire against.
//
// This is explicitly NOT a full account-management feature: no persistence, no
// multi-user login flow, no credential encryption beyond whatever the
// OS/process environment already provides. A real account-management feature
// needs its own spec/plan pass.
//
// Required env vars for account ID "test":
//
//	IMAPIO_ACCOUNT_TEST_HOST      e.g. "localhost"
//	IMAPIO_ACCOUNT_TEST_PORT      e.g. "3143"
//	IMAPIO_ACCOUNT_TEST_TLS_MODE  one of "tls", "starttls", "none" (case-insensitive)
//	IMAPIO_ACCOUNT_TEST_USERNAME  e.g. "test@example.com"
//	IMAPIO_ACCOUNT_TEST_SECRET    e.g. "testpass"
//
// All five are required; ResolveAccount returns an error naming the missing
// variable(s) rather than panicking, so callers can surface a clear message.
func ResolveAccount(accountID string) (imap.SessionConfig, error) {
	if accountID == "" {
		return imap.SessionConfig{}, fmt.Errorf("config: ResolveAccount: accountID must not be empty")
	}

	prefix := "IMAPIO_ACCOUNT_" + strings.ToUpper(accountID) + "_"

	var missing []string
	lookup := func(field string) string {
		v, ok := os.LookupEnv(prefix + field)
		if !ok || v == "" {
			missing = append(missing, prefix+field)
		}
		return v
	}

	host := lookup("HOST")
	portStr := lookup("PORT")
	tlsModeStr := lookup("TLS_MODE")
	username := lookup("USERNAME")
	secret := lookup("SECRET")

	if len(missing) > 0 {
		return imap.SessionConfig{}, fmt.Errorf(
			"config: ResolveAccount(%q): missing required env var(s): %s",
			accountID, strings.Join(missing, ", "),
		)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		return imap.SessionConfig{}, fmt.Errorf(
			"config: ResolveAccount(%q): invalid %sPORT %q: not an integer",
			accountID, prefix, portStr,
		)
	}

	tlsMode, err := parseTLSMode(tlsModeStr)
	if err != nil {
		return imap.SessionConfig{}, fmt.Errorf(
			"config: ResolveAccount(%q): invalid %sTLS_MODE: %w",
			accountID, prefix, err,
		)
	}

	return imap.SessionConfig{
		AccountID: accountID,
		Host:      host,
		Port:      port,
		TLSMode:   tlsMode,
		Username:  username,
		Secret:    secret,
	}, nil
}

// ResolveSMTPAccount is the SMTP-side sibling of ResolveAccount (S005a),
// resolving an AccountID -> smtp.SMTPConfig purely from environment
// variables named IMAPIO_ACCOUNT_<ID>_SMTP_<FIELD>, where <ID> is
// accountID uppercased. Same stopgap scope as ResolveAccount: it exists
// solely so backend/cmd/server/main.go and quickstart.md's Amendment §7
// end-to-end checks have a real smtp.SMTPConfig to wire against — no
// persistence, no multi-user login flow, no credential encryption beyond
// whatever the OS/process environment already provides.
//
// Required env vars for account ID "test":
//
//	IMAPIO_ACCOUNT_TEST_SMTP_HOST      e.g. "localhost"
//	IMAPIO_ACCOUNT_TEST_SMTP_PORT      e.g. "3587"
//	IMAPIO_ACCOUNT_TEST_SMTP_TLS_MODE  one of "tls", "starttls", "none" (case-insensitive)
//	IMAPIO_ACCOUNT_TEST_SMTP_USERNAME  e.g. "test@example.com"
//	IMAPIO_ACCOUNT_TEST_SMTP_SECRET    e.g. "testpass"
//
// All five are required; ResolveSMTPAccount returns an error naming the
// missing variable(s) rather than panicking, so callers can surface a clear
// message.
func ResolveSMTPAccount(accountID string) (smtp.SMTPConfig, error) {
	if accountID == "" {
		return smtp.SMTPConfig{}, fmt.Errorf("config: ResolveSMTPAccount: accountID must not be empty")
	}

	prefix := "IMAPIO_ACCOUNT_" + strings.ToUpper(accountID) + "_SMTP_"

	var missing []string
	lookup := func(field string) string {
		v, ok := os.LookupEnv(prefix + field)
		if !ok || v == "" {
			missing = append(missing, prefix+field)
		}
		return v
	}

	host := lookup("HOST")
	portStr := lookup("PORT")
	tlsModeStr := lookup("TLS_MODE")
	username := lookup("USERNAME")
	secret := lookup("SECRET")

	if len(missing) > 0 {
		return smtp.SMTPConfig{}, fmt.Errorf(
			"config: ResolveSMTPAccount(%q): missing required env var(s): %s",
			accountID, strings.Join(missing, ", "),
		)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		return smtp.SMTPConfig{}, fmt.Errorf(
			"config: ResolveSMTPAccount(%q): invalid %sPORT %q: not an integer",
			accountID, prefix, portStr,
		)
	}

	tlsMode, err := parseTLSMode(tlsModeStr)
	if err != nil {
		return smtp.SMTPConfig{}, fmt.Errorf(
			"config: ResolveSMTPAccount(%q): invalid %sTLS_MODE: %w",
			accountID, prefix, err,
		)
	}

	return smtp.SMTPConfig{
		AccountID: accountID,
		Host:      host,
		Port:      port,
		TLSMode:   tlsMode,
		Username:  username,
		Secret:    secret,
	}, nil
}

// ErrSieveNotConfigured is returned by ResolveSieveAccount when none of the
// account's Sieve-side env vars are set at all — a normal, expected state
// (data-model.md "SieveConfig" validation note: "absence of Sieve config for
// an account is a normal, expected state, not an error"), distinct from both
// a zero-value SieveConfig and from a partial/malformed configuration (which
// still returns a descriptive error, not ErrSieveNotConfigured, so a typo'd
// env var doesn't silently look like "Sieve not offered"). Callers (the
// REST handler layer, per contracts/sieve-engine.go.md's "Not-configured is
// not an error type on this interface") use errors.Is(err,
// config.ErrSieveNotConfigured) to distinguish this case from every other
// resolution failure and report "Sieve not available for this account"
// without ever attempting a ManageSieve connection.
var ErrSieveNotConfigured = errors.New("config: no Sieve configuration for this account")

// ResolveSieveAccount is the Sieve-side sibling of ResolveAccount/
// ResolveSMTPAccount (G011), resolving an AccountID -> sieve.SieveConfig
// purely from environment variables named IMAPIO_ACCOUNT_<ID>_SIEVE_<FIELD>,
// where <ID> is accountID uppercased. Same stopgap scope as the other two
// resolvers: no persistence, no multi-user login flow, no credential
// encryption beyond whatever the OS/process environment already provides.
//
// Unlike ResolveAccount/ResolveSMTPAccount, an account with none of its
// Sieve env vars set is not an error: ResolveSieveAccount returns
// ErrSieveNotConfigured (data-model.md "SieveConfig" validation note), since
// not every account is expected to have a ManageSieve endpoint. A partially
// set group (some but not all of the five vars present) is still a
// configuration error, distinct from "not configured at all", since that
// almost always indicates a typo rather than an intentional absence.
//
// Required env vars for account ID "test" (all-or-nothing):
//
//	IMAPIO_ACCOUNT_TEST_SIEVE_HOST      e.g. "localhost"
//	IMAPIO_ACCOUNT_TEST_SIEVE_PORT      e.g. "4190"
//	IMAPIO_ACCOUNT_TEST_SIEVE_TLS_MODE  one of "tls", "starttls", "none" (case-insensitive)
//	IMAPIO_ACCOUNT_TEST_SIEVE_USERNAME  e.g. "test@example.com"
//	IMAPIO_ACCOUNT_TEST_SIEVE_SECRET    e.g. "testpass"
func ResolveSieveAccount(accountID string) (sieve.SieveConfig, error) {
	if accountID == "" {
		return sieve.SieveConfig{}, fmt.Errorf("config: ResolveSieveAccount: accountID must not be empty")
	}

	prefix := "IMAPIO_ACCOUNT_" + strings.ToUpper(accountID) + "_SIEVE_"

	fields := []string{"HOST", "PORT", "TLS_MODE", "USERNAME", "SECRET"}
	values := make(map[string]string, len(fields))
	var present, missing []string
	for _, field := range fields {
		v, ok := os.LookupEnv(prefix + field)
		if !ok || v == "" {
			missing = append(missing, prefix+field)
			continue
		}
		present = append(present, field)
		values[field] = v
	}

	if len(present) == 0 {
		return sieve.SieveConfig{}, ErrSieveNotConfigured
	}
	if len(missing) > 0 {
		return sieve.SieveConfig{}, fmt.Errorf(
			"config: ResolveSieveAccount(%q): missing required env var(s): %s",
			accountID, strings.Join(missing, ", "),
		)
	}

	port, err := strconv.Atoi(values["PORT"])
	if err != nil {
		return sieve.SieveConfig{}, fmt.Errorf(
			"config: ResolveSieveAccount(%q): invalid %sPORT %q: not an integer",
			accountID, prefix, values["PORT"],
		)
	}

	tlsMode, err := parseTLSMode(values["TLS_MODE"])
	if err != nil {
		return sieve.SieveConfig{}, fmt.Errorf(
			"config: ResolveSieveAccount(%q): invalid %sTLS_MODE: %w",
			accountID, prefix, err,
		)
	}

	return sieve.SieveConfig{
		AccountID: accountID,
		Host:      values["HOST"],
		Port:      port,
		TLSMode:   tlsMode,
		Username:  values["USERNAME"],
		Secret:    values["SECRET"],
	}, nil
}

// parseTLSMode maps a case-insensitive string to an imap.TLSMode.
func parseTLSMode(s string) (imap.TLSMode, error) {
	switch strings.ToLower(s) {
	case string(imap.TLSModeTLS):
		return imap.TLSModeTLS, nil
	case string(imap.TLSModeStartTLS):
		return imap.TLSModeStartTLS, nil
	case string(imap.TLSModeNone):
		return imap.TLSModeNone, nil
	default:
		return "", fmt.Errorf("unrecognized TLS mode %q (want tls, starttls, or none)", s)
	}
}
