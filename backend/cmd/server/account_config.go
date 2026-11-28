package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/secrets"
	"github.com/imapio/webmail/backend/internal/sieve"
	"github.com/imapio/webmail/backend/internal/smtp"
)

// imapSessionConfig builds account's IMAP session settings, dialling as
// dialFor decides for the host.
func imapSessionConfig(keyring *secrets.Keyring, dialFor auth.DialPolicy, account auth.MailAccount) (imap.SessionConfig, error) {
	secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil {
		return imap.SessionConfig{}, err
	}
	return imap.SessionConfig{
		AccountID: account.ID,
		Host:      account.IMAPHost,
		Port:      account.IMAPPort,
		TLSMode:   account.IMAPTLSMode,
		Username:  account.IMAPUsername,
		Secret:    string(secret),
		Dial:      dialFor(account.IMAPHost),
	}, nil
}

// requestAccount returns the Mail Account RequireAccountOwnership resolved
// for this request, provided it is the one asked for.
func requestAccount(ctx context.Context, accountID string) (auth.MailAccount, bool) {
	account, ok := api.AccountFromContext(ctx)
	if !ok || account.ID != accountID {
		return auth.MailAccount{}, false
	}
	return account, true
}

// errAccountNotResolved means a resolver ran without the ownership
// middleware in front of it: a wiring error, never a client error.
func errAccountNotResolved(accountID string) error {
	return fmt.Errorf("auth: account %q was not resolved by the ownership check", accountID)
}

// smtpConfigResolver builds the send endpoint's SMTP settings from the
// account the ownership middleware put in the request context. An account
// without them is config.ErrSMTPNotConfigured (409 smtp_not_configured).
func smtpConfigResolver(keyring *secrets.Keyring, dialFor auth.DialPolicy) api.SmtpConfigResolver {
	return func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return smtp.SMTPConfig{}, errAccountNotResolved(accountID)
		}
		return smtpConfigFor(keyring, dialFor, account)
	}
}

// smtpConfigFor is account's outgoing server settings with its secret
// decrypted; config.ErrSMTPNotConfigured when it has none.
func smtpConfigFor(keyring *secrets.Keyring, dialFor auth.DialPolicy, account auth.MailAccount) (smtp.SMTPConfig, error) {
	if account.SMTPHost == nil || account.SMTPUsername == nil || account.SMTPSecretEncrypted == nil {
		return smtp.SMTPConfig{}, fmt.Errorf("account %q: %w", account.ID, config.ErrSMTPNotConfigured)
	}
	secret, err := keyring.Open(account.SMTPSecretEncrypted, auth.SMTPSecretColumn.AD(account.ID))
	if err != nil {
		return smtp.SMTPConfig{}, err
	}
	tlsMode := account.IMAPTLSMode
	if account.SMTPTLSMode != nil {
		tlsMode = *account.SMTPTLSMode
	}
	port := 0
	if account.SMTPPort != nil {
		port = *account.SMTPPort
	}
	return smtp.SMTPConfig{
		AccountID: account.ID,
		Host:      *account.SMTPHost,
		Port:      port,
		TLSMode:   tlsMode,
		Username:  *account.SMTPUsername,
		Secret:    string(secret),
		Dial:      dialFor(*account.SMTPHost),
	}, nil
}

// sieveSources is where sieveConfigResolver finds Sieve settings besides
// the account's stored ones. Every field may be nil.
type sieveSources struct {
	// operator's `servers` entry for the account's domain, when it names a
	// sieve server, overrides the stored settings, as for IMAP and SMTP.
	operator *config.Config
	// finder looks up and stores settings for an account that has none.
	finder *auth.SieveFinder
	// user reads the stored User: a primary account's address is the
	// User's sign-in address.
	user func(ctx context.Context, userID string) (auth.User, error)
}

// address is the account's address: the User's sign-in address for the
// primary account, else the IMAP username (which may not be an address).
func (src sieveSources) address(ctx context.Context, account auth.MailAccount) (string, error) {
	if account.IsPrimary && src.user != nil {
		if u, ok := api.UserFromContext(ctx); ok {
			stored, err := src.user(ctx, u.ID)
			if err != nil {
				return "", err
			}
			if stored.SignInAddress != nil {
				return *stored.SignInAddress, nil
			}
		}
	}
	return account.IMAPUsername, nil
}

// sieveConfigResolver builds the Sieve endpoints' settings for the account
// the ownership middleware put in the request context: a matching
// `servers` entry's sieve, else the stored settings, else settings found
// now (src.finder, at most once an hour per account). With none,
// config.ErrSieveNotConfigured (404 sieve_not_configured). The configured
// and found servers log in with the IMAP username and password.
func sieveConfigResolver(keyring *secrets.Keyring, dialFor auth.DialPolicy, src sieveSources) api.SieveConfigResolver {
	return func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return sieve.SieveConfig{}, errAccountNotResolved(accountID)
		}
		address := ""
		if src.operator != nil || (src.finder != nil && !auth.HasSieve(account)) {
			a, err := src.address(ctx, account)
			if err != nil {
				return sieve.SieveConfig{}, err
			}
			address = a
		}
		if src.operator != nil {
			_, domain, _ := strings.Cut(address, "@")
			if s, ok := src.operator.ServerFor(domain); ok && !s.IsDefault && s.Sieve != nil {
				secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
				if err != nil {
					return sieve.SieveConfig{}, err
				}
				return sieve.SieveConfig{
					AccountID: account.ID,
					Host:      s.Sieve.Host,
					Port:      s.Sieve.Port,
					TLSMode:   imap.TLSMode(s.Sieve.TLS),
					Username:  account.IMAPUsername,
					Secret:    string(secret),
					Dial:      dialFor(s.Sieve.Host),
				}, nil
			}
		}
		if !auth.HasSieve(account) {
			found, ok := src.finder.Fill(ctx, account, address)
			if !ok {
				return sieve.SieveConfig{}, config.ErrSieveNotConfigured
			}
			account = found
		}
		username, encrypted, ad := auth.SieveLogin(account)
		secret, err := keyring.Open(encrypted, ad)
		if err != nil {
			return sieve.SieveConfig{}, err
		}
		tlsMode := account.IMAPTLSMode
		if account.SieveTLSMode != nil {
			tlsMode = *account.SieveTLSMode
		}
		port := 0
		if account.SievePort != nil {
			port = *account.SievePort
		}
		return sieve.SieveConfig{
			AccountID: account.ID,
			Host:      *account.SieveHost,
			Port:      port,
			TLSMode:   tlsMode,
			Username:  username,
			Secret:    string(secret),
			Dial:      dialFor(*account.SieveHost),
		}, nil
	}
}
