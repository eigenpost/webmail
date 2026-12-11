package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// mailCredentials opens what an account signs in to its mail servers with:
// the stored passwords through the keyring, or, for a provider account,
// access tokens from its grant. tokens is nil when no provider is
// configured.
type mailCredentials struct {
	keyring *secrets.Keyring
	tokens  *provider.Tokens
	// identity gives the access tokens of mailboxes on the bundled server,
	// whose IMAP host is bundledIMAPHost; nil when they keep their password.
	identity        *identity.Tokens
	bundledIMAPHost string
}

// signsInWithTokens reports whether account signs in with tokens from the
// bundled server's identity service: an eigenpost account, or a password
// account on the bundled server once the service is set up, whose stored
// password the first token request trades and deletes.
func (c mailCredentials) signsInWithTokens(account auth.MailAccount) bool {
	if account.SignsInWithTokens() {
		return true
	}
	return c.identity != nil && !account.IsProvider() && c.bundledIMAPHost != "" && sameMailHost(account.IMAPHost, c.bundledIMAPHost)
}

// errIdentityOff answers an account that signs in with tokens while the
// identity service isn't set up: it holds no password, so it must sign in
// again, which stores one.
var errIdentityOff = errors.New("the account signs in with tokens, but the bundled server's identity service isn't set up")

// identityToken is account's access token source at the identity service,
// with a refused sign-in as reauth, which marks the account as needing to
// sign in again as a refused password does.
func (c mailCredentials) identityToken(account auth.MailAccount, reauth func(error) error) func(ctx context.Context) (string, error) {
	if c.identity == nil {
		return func(context.Context) (string, error) { return "", reauth(errIdentityOff) }
	}
	source := c.identity.Source(account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, identity.ErrInvalidGrant) {
			return "", reauth(err)
		}
		return token, err
	}
}

func imapReauth(err error) error  { return &imap.ErrReauthRequired{Err: err} }
func smtpReauth(err error) error  { return &smtp.ErrReauthRequired{Err: err} }
func sieveReauth(err error) error { return &sieve.ErrReauthRequired{Err: err} }

// imapToken is account's access token source for IMAP: a grant the
// provider refused is a refused sign-in, so the account is marked as
// needing to sign in again as for a refused password.
func (c mailCredentials) imapToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &imap.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}

// smtpToken is imapToken for SMTP.
func (c mailCredentials) smtpToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &smtp.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}

// imapSessionConfig builds account's IMAP session settings, dialling as
// dialFor decides for the host. A provider account signs in with an access
// token; its fixed hosts still dial through the same policy.
func imapSessionConfig(creds mailCredentials, dialFor auth.DialPolicy, account auth.MailAccount) (imap.SessionConfig, error) {
	cfg := imap.SessionConfig{
		AccountID: account.ID,
		Host:      account.IMAPHost,
		Port:      account.IMAPPort,
		TLSMode:   account.IMAPTLSMode,
		Username:  account.IMAPUsername,
		Dial:      dialFor(account.IMAPHost),
	}
	if account.IsProvider() {
		token, err := creds.imapToken(account)
		if err != nil {
			return imap.SessionConfig{}, err
		}
		cfg.Token = token
		return cfg, nil
	}
	if creds.signsInWithTokens(account) {
		cfg.Token = creds.identityToken(account, imapReauth)
		return cfg, nil
	}
	secret, err := creds.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil {
		return imap.SessionConfig{}, err
	}
	cfg.Secret = string(secret)
	return cfg, nil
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
func smtpConfigResolver(creds mailCredentials, dialFor auth.DialPolicy) api.SmtpConfigResolver {
	return func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return smtp.SMTPConfig{}, errAccountNotResolved(accountID)
		}
		return smtpConfigFor(creds, dialFor, account)
	}
}

// smtpConfigFor is account's outgoing server settings with its secret
// decrypted, or for a provider account its access token source;
// config.ErrSMTPNotConfigured when it has none.
func smtpConfigFor(creds mailCredentials, dialFor auth.DialPolicy, account auth.MailAccount) (smtp.SMTPConfig, error) {
	if account.SMTPHost == nil || account.SMTPUsername == nil || (account.SMTPSecretEncrypted == nil && !account.IsProvider() && !creds.signsInWithTokens(account)) {
		return smtp.SMTPConfig{}, fmt.Errorf("account %q: %w", account.ID, config.ErrSMTPNotConfigured)
	}
	tlsMode := account.IMAPTLSMode
	if account.SMTPTLSMode != nil {
		tlsMode = *account.SMTPTLSMode
	}
	port := 0
	if account.SMTPPort != nil {
		port = *account.SMTPPort
	}
	cfg := smtp.SMTPConfig{
		AccountID: account.ID,
		Host:      *account.SMTPHost,
		Port:      port,
		TLSMode:   tlsMode,
		Username:  *account.SMTPUsername,
		Dial:      dialFor(*account.SMTPHost),
	}
	if account.IsProvider() {
		token, err := creds.smtpToken(account)
		if err != nil {
			return smtp.SMTPConfig{}, err
		}
		cfg.Token = token
		return cfg, nil
	}
	if creds.signsInWithTokens(account) {
		cfg.Token = creds.identityToken(account, smtpReauth)
		return cfg, nil
	}
	secret, err := creds.keyring.Open(account.SMTPSecretEncrypted, auth.SMTPSecretColumn.AD(account.ID))
	if err != nil {
		return smtp.SMTPConfig{}, err
	}
	cfg.Secret = string(secret)
	return cfg, nil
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
	// bundledIMAPHost marks the accounts on the bundled server; "" without
	// one. bundledSieve is its ManageSieve server, nil when it offers none.
	bundledIMAPHost string
	bundledSieve    *config.Endpoint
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
func sieveConfigResolver(creds mailCredentials, dialFor auth.DialPolicy, src sieveSources) api.SieveConfigResolver {
	keyring := creds.keyring
	return func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return sieve.SieveConfig{}, errAccountNotResolved(accountID)
		}
		// Google and Microsoft offer no ManageSieve: such an account answers
		// as one without a Sieve server, and nothing is dialled.
		if account.IsProvider() {
			return sieve.SieveConfig{}, config.ErrSieveNotConfigured
		}
		// The bundled server's own ManageSieve, as the operator file names it
		// now, or none.
		if src.bundledIMAPHost != "" && sameMailHost(account.IMAPHost, src.bundledIMAPHost) {
			if src.bundledSieve == nil {
				return sieve.SieveConfig{}, config.ErrSieveNotConfigured
			}
			e := src.bundledSieve
			cfg := sieve.SieveConfig{
				AccountID: account.ID,
				Host:      e.Host,
				Port:      e.Port,
				TLSMode:   imap.TLSMode(e.TLS),
				Username:  account.IMAPUsername,
				Dial:      dialFor(e.Host),
			}
			if creds.signsInWithTokens(account) {
				cfg.Token = creds.identityToken(account, sieveReauth)
				return cfg, nil
			}
			secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
			if err != nil {
				return sieve.SieveConfig{}, err
			}
			cfg.Secret = string(secret)
			return cfg, nil
		}
		// A token account away from the bundled server (its settings
		// changed) has no password for any other ManageSieve server.
		if account.SignsInWithTokens() {
			return sieve.SieveConfig{}, config.ErrSieveNotConfigured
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
