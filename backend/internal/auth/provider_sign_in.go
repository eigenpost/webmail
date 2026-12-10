package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// ProviderServer is one of a provider's fixed mail servers.
type ProviderServer struct {
	Host    string
	Port    int
	TLSMode imap.TLSMode
}

// ProviderLogin is a finished sign-in at Google or Microsoft, before the
// mail server has proved it: the address is only the ID token's claim until
// an IMAP sign-in with AccessToken succeeds.
type ProviderLogin struct {
	// Kind is SignInGoogle or SignInMicrosoft.
	Kind    string
	Address string
	// RefreshToken is the grant to store; empty when the provider gave none.
	RefreshToken string // never logged
	AccessToken  string // never logged
	// Scopes are the scopes the grant holds, space-separated.
	Scopes     string
	IMAP, SMTP ProviderServer
	// ClientIP and Host are as in LoginRequest.
	ClientIP netip.Addr
	Host     string
}

// proveMailbox signs in to the provider's IMAP server as p.Address with
// p.AccessToken: only a token for that very mailbox opens it. A server out of
// reach is *imap.ErrUnavailable; any refusal is ErrInvalidCredentials.
func (s *service) proveMailbox(ctx context.Context, p ProviderLogin, addr string) error {
	token := p.AccessToken
	err := s.connectIMAP(ctx, imap.SessionConfig{
		Host:     p.IMAP.Host,
		Port:     p.IMAP.Port,
		TLSMode:  p.IMAP.TLSMode,
		Username: addr,
		Token:    func(context.Context) (string, error) { return token, nil },
		Dial:     s.dial(p.IMAP.Host),
	})
	if err == nil {
		return nil
	}
	var unavailable *imap.ErrUnavailable
	switch {
	case errors.Is(err, discovery.ErrBlockedAddress):
		slog.Default().WarnContext(ctx, "auth: provider sign-in refused: the mail server's address is not allowed", "provider", p.Kind, "imapHost", p.IMAP.Host)
		return ErrInvalidCredentials
	case errors.As(err, &unavailable):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	}
	slog.Default().InfoContext(ctx, "auth: provider sign-in refused: the mail server did not accept the token", "provider", p.Kind, "domain", domainOf(addr), "error", err)
	return ErrInvalidCredentials
}

// providerAccount is the account row for a provider sign-in, its grant
// sealed for id.
func (s *service) providerAccount(id string, p ProviderLogin, addr string) (MailAccount, error) {
	grant, err := s.keys.Seal([]byte(p.RefreshToken), ProviderGrantColumn.AD(id))
	if err != nil {
		return MailAccount{}, fmt.Errorf("seal provider grant: %w", err)
	}
	smtpHost, smtpPort, smtpTLS, username := p.SMTP.Host, p.SMTP.Port, p.SMTP.TLSMode, addr
	return MailAccount{
		ID:          id,
		IMAPHost:    p.IMAP.Host,
		IMAPPort:    p.IMAP.Port,
		IMAPTLSMode: p.IMAP.TLSMode,
		// Both providers sign in with the full address.
		IMAPUsername: addr,
		SMTPHost:     &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &username,
		SignInKind:             p.Kind,
		ProviderGrantEncrypted: grant,
		ProviderScopes:         p.Scopes,
		CredentialStatus:       CredentialStatusOK,
	}, nil
}

// ProviderSignIn implements Service.ProviderSignIn.
func (s *service) ProviderSignIn(ctx context.Context, p ProviderLogin) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}
	ip := ipKey(p.ClientIP)
	addr, err := config.NormalizeAddress(p.Address)
	if err != nil {
		if _, wait, ok := s.signInLimit.Acquire(ip); !ok {
			return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", "", wait)
		}
		return LoginResult{}, ErrInvalidCredentials
	}
	// As at a password sign-in: the limit, then where the address may sign
	// in, then the rules, all before the mail server is asked. The attempt
	// counts as a failure unless handed back.
	attempt, wait, ok := s.signInLimit.Acquire(addressKey(addr), ip)
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", addr, wait)
	}
	if err := s.checkSignInAddress(ctx, addr, p.Host); err != nil {
		var wrong *ErrWrongAddress
		if !errors.As(err, &wrong) {
			attempt.Release()
		}
		return LoginResult{}, err
	}
	user, err := s.providerSignIn(ctx, p, addr)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return LoginResult{}, err
	case err != nil:
		attempt.Release()
		return LoginResult{}, err
	}
	attempt.Release()
	s.signInLimit.Reset(addressKey(addr))
	return s.finishSignIn(ctx, user)
}

// providerSignIn is ProviderSignIn after the limit: the rules, the proof,
// then the User, created the first time.
func (s *service) providerSignIn(ctx context.Context, p ProviderLogin, addr string) (User, error) {
	if !s.signInAllowed(ctx, addr, p.Kind) {
		if err := s.signInUndecided(ctx, addr, p.Kind); err != nil {
			slog.Default().WarnContext(ctx, "auth: provider sign-in refused for now: the bundled server's domains aren't known yet", "domain", domainOf(addr))
			return User{}, err
		}
		slog.Default().InfoContext(ctx, "auth: provider sign-in refused: the rules do not let the address sign in", "domain", domainOf(addr))
		return User{}, ErrInvalidCredentials
	}
	user, err := s.store.FindUserBySignInAddress(ctx, addr)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return User{}, fmt.Errorf("auth: provider sign-in: %w", err)
	}
	var primary MailAccount
	if exists {
		primary, err = s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
		if err != nil {
			return User{}, fmt.Errorf("auth: provider sign-in: %w", err)
		}
	}
	if err := s.proveMailbox(ctx, p, addr); err != nil {
		return User{}, err
	}

	if !exists {
		if p.RefreshToken == "" {
			return User{}, ErrProviderGrantNeeded
		}
		id, err := NewRowID()
		if err != nil {
			return User{}, fmt.Errorf("auth: provider sign-in: %w", err)
		}
		account, err := s.providerAccount(id, p, addr)
		if err != nil {
			return User{}, fmt.Errorf("auth: provider sign-in: %w", err)
		}
		user, _, err = s.store.CreateSignedInUser(ctx, account, addr)
		if errors.Is(err, ErrSignInAddressTaken) {
			// Another first sign-in for this address won the race: sign in
			// as the User it created.
			user, err = s.store.FindUserBySignInAddress(ctx, addr)
		}
		if err != nil {
			return User{}, fmt.Errorf("auth: provider sign-in: create user: %w", err)
		}
		slog.Default().InfoContext(ctx, "auth: provider sign-in created a user", "provider", p.Kind, "domain", domainOf(addr), "userID", user.ID)
		return user, nil
	}

	// A User who signs in with a password, or through the other provider,
	// signs in all the same, since the mailbox was proved, and keeps how
	// their account signs in.
	if primary.SignInKind != p.Kind {
		return user, nil
	}
	switch {
	case p.RefreshToken != "":
		if err := s.storeProviderGrant(ctx, user.ID, primary, p.RefreshToken, p.Scopes); err != nil {
			return User{}, fmt.Errorf("auth: provider sign-in: %w", err)
		}
	case primary.CredentialStatus != CredentialStatusOK || len(primary.ProviderGrantEncrypted) == 0:
		// The stored grant stopped working and the provider gave no new one.
		return User{}, ErrProviderGrantNeeded
	}
	return user, nil
}

// storeProviderGrant replaces account's grant and marks it working again,
// then closes its connections so the next ones use the new grant.
func (s *service) storeProviderGrant(ctx context.Context, userID string, account MailAccount, refresh, scopes string) error {
	grant, err := s.keys.Seal([]byte(refresh), ProviderGrantColumn.AD(account.ID))
	if err != nil {
		return fmt.Errorf("seal provider grant: %w", err)
	}
	if err := s.store.SetProviderGrant(ctx, userID, account.ID, grant, s.now()); err != nil {
		return err
	}
	if err := s.store.SetProviderScopes(ctx, userID, account.ID, scopes); err != nil {
		return err
	}
	if account.CredentialStatus != CredentialStatusOK {
		if err := s.store.SetMailAccountCredentialStatus(ctx, userID, account.ID, CredentialStatusOK); err != nil {
			return err
		}
	}
	if s.closer != nil {
		s.closeConnections(ctx, "provider grant", func() error { return s.closer.CloseAccount(ctx, account.ID) })
	}
	return nil
}

// AddProviderAccount implements Service.AddProviderAccount.
func (s *service) AddProviderAccount(ctx context.Context, userID string, p ProviderLogin) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	addr, err := config.NormalizeAddress(p.Address)
	if err != nil {
		return AccountSummary{}, ErrInvalidCredentials
	}
	if err := s.addRefused(ctx, userID, addr, p.Kind); err != nil {
		return AccountSummary{}, err
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add provider account: %w", err)
	}
	accounts, err := s.store.ListMailAccounts(ctx, userID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add provider account: %w", err)
	}
	for _, a := range accounts {
		if s.accountAddress(user, a) == addr {
			return AccountSummary{}, ErrAccountExists
		}
	}
	if err := s.proveMailbox(ctx, p, addr); err != nil {
		return AccountSummary{}, err
	}
	if p.RefreshToken == "" {
		return AccountSummary{}, ErrProviderGrantNeeded
	}
	id, err := NewRowID()
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add provider account: %w", err)
	}
	account, err := s.providerAccount(id, p, addr)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add provider account: %w", err)
	}
	account.OwnerUserID = userID
	created, err := s.store.InsertMailAccount(ctx, account)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add provider account: %w", err)
	}
	return s.toAccountSummary(created), nil
}

// accountAddress is the address an account is for: the User's sign-in
// address for the primary account, else its IMAP username, normalised when
// it is an address.
func (s *service) accountAddress(user User, a MailAccount) string {
	if a.IsPrimary && user.SignInAddress != nil {
		return *user.SignInAddress
	}
	if addr, err := config.NormalizeAddress(a.IMAPUsername); err == nil {
		return addr
	}
	return a.IMAPUsername
}

// RenewProviderAccount implements Service.RenewProviderAccount.
func (s *service) RenewProviderAccount(ctx context.Context, userID, accountID string, p ProviderLogin, switching bool) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	addr, err := config.NormalizeAddress(p.Address)
	if err != nil {
		return AccountSummary{}, ErrAccountMismatch
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: renew provider account: %w", err)
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: renew provider account: %w", err)
	}
	// Renewing needs an account of this provider; switching, a password
	// account at this provider's server. Either way, for the address that
	// just signed in.
	sameKind := account.SignInKind == p.Kind
	if switching {
		sameKind = !account.IsProvider() && hostEqual(account.IMAPHost, p.IMAP.Host)
	}
	if !sameKind || s.accountAddress(user, account) != addr {
		slog.Default().InfoContext(ctx, "auth: provider sign-in refused: not this account's", "provider", p.Kind, "accountID", accountID, "switch", switching)
		return AccountSummary{}, ErrAccountMismatch
	}
	if err := s.proveMailbox(ctx, p, addr); err != nil {
		return AccountSummary{}, err
	}
	if p.RefreshToken == "" {
		return AccountSummary{}, ErrProviderGrantNeeded
	}

	if !switching {
		if err := s.storeProviderGrant(ctx, userID, account, p.RefreshToken, p.Scopes); err != nil {
			return AccountSummary{}, fmt.Errorf("auth: renew provider account: %w", err)
		}
	} else {
		moved, err := s.providerAccount(account.ID, p, addr)
		if err != nil {
			return AccountSummary{}, fmt.Errorf("auth: switch account: %w", err)
		}
		// The stored passwords go: the provider signs the account in now.
		if err := s.store.SwitchMailAccountToProvider(ctx, userID, account.ID, moved, s.now()); err != nil {
			return AccountSummary{}, fmt.Errorf("auth: switch account: %w", err)
		}
		if s.closer != nil {
			s.closeConnections(ctx, "switch to provider", func() error { return s.closer.CloseAccount(ctx, account.ID) })
		}
		slog.Default().InfoContext(ctx, "auth: account switched to provider sign-in", "provider", p.Kind, "accountID", account.ID)
	}
	updated, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: renew provider account: %w", err)
	}
	return s.toAccountSummary(updated), nil
}

func hostEqual(a, b string) bool {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }
	return norm(a) == norm(b)
}
