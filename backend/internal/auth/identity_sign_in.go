package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// IdentityService is the bundled server's identity service, with the access
// tokens Eigenpost keeps in memory for the accounts on it. *identity.Tokens is
// the one.
type IdentityService interface {
	// PasswordGrant trades a mailbox's password for a session.
	PasswordGrant(ctx context.Context, req identity.PasswordRequest) (identity.Grant, error)
	// Revoke ends a session.
	Revoke(ctx context.Context, sessionID string) error
	// Keep caches the access token of a grant just stored for accountID.
	Keep(accountID string, g identity.Grant)
	// FactorGrant finishes a password sign-in with its second factor.
	FactorGrant(ctx context.Context, req identity.FactorRequest) (identity.Grant, error)
	// SendFactorEmail mails a code for the sign-in a factor token continues.
	SendFactorEmail(ctx context.Context, factorToken string, clientIP netip.Addr) error
	// CheckReset asks whether a password reset of a mailbox may go on, given
	// the code the person sent ("" for none).
	CheckReset(ctx context.Context, address, code string, clientIP netip.Addr) error
	// PasskeyOptions and PasskeyGrant sign in with a passkey alone.
	PasskeyOptions(ctx context.Context, rpID, origin string) (identity.PasskeyChallenge, error)
	PasskeyGrant(ctx context.Context, req identity.PasskeyRequest) (identity.Grant, error)
	// SetupRequired reports whether accountID's tokens work only to set up a
	// second factor.
	SetupRequired(ctx context.Context, userID, accountID string) (bool, error)
	// ImportFactor moves an authenticator app and its unused recovery codes
	// to an account without factors.
	ImportFactor(ctx context.Context, userID, accountID, secret string, recoveryHashes []string) error
	// ListFactors lists accountID's second factors.
	ListFactors(ctx context.Context, userID, accountID string) (identity.FactorList, error)
	// BeginVerify and VerifyFactor check that the person holds one of
	// accountID's factors now.
	BeginVerify(ctx context.Context, userID, accountID, rpID, origin string) (identity.PasskeyChallenge, error)
	VerifyFactor(ctx context.Context, userID, accountID string, check identity.FactorCheck) error
	// RemoveFactor removes one of accountID's factors.
	RemoveFactor(ctx context.Context, userID, accountID string, id int64) error
}

// WithIdentity has mailboxes on the bundled server sign in with tokens from
// its identity service: their password is traded for a session and never
// stored. Without it they keep their stored password.
func WithIdentity(id IdentityService) ServiceOption {
	return func(s *service) { s.identity = id }
}

// WithSecondFactorRequired tells which addresses' domains on the bundled
// server require a second factor, so a change that would remove the only one
// is refused before anything is sent.
func WithSecondFactorRequired(required func(ctx context.Context, address string) (bool, error)) ServiceOption {
	return func(s *service) { s.factorRequired = required }
}

// identityHost reports whether a mailbox whose IMAP host is host signs in
// with tokens: it is on the bundled server and the identity service is set up.
func (s *service) identityHost(host string) bool {
	return s.identity != nil && s.bundledIMAPHost != "" && normalHost(host) == s.bundledIMAPHost
}

// identityFor reports whether the account signs in with tokens: an
// eigenpost account, or a password account on the bundled server, which
// trades its password at its next use.
func (s *service) identityFor(a MailAccount) bool {
	return !a.IsProvider() && s.identityHost(a.IMAPHost)
}

// tradePassword trades password for a session as username, naming the
// request's visitor to the identity service.
func (s *service) tradePassword(ctx context.Context, username, password string) (identity.Grant, error) {
	return s.tradePasswordAt(ctx, username, password, "")
}

// tradePasswordAt is tradePassword from the page at origin, so an account with
// a passkey gets the options to use it; "" names no page.
func (s *service) tradePasswordAt(ctx context.Context, username, password, origin string) (identity.Grant, error) {
	client := SignInClientFrom(ctx)
	req := identity.PasswordRequest{
		Username:  username,
		Password:  password,
		ClientIP:  client.Address,
		UserAgent: client.UserAgent,
	}
	if rpID, ok := relyingParty(origin); ok {
		req.RPID, req.Origin = rpID, origin
	}
	return s.identity.PasswordGrant(ctx, req)
}

// signInRefusal is a failed trade as signing in answers it: a refused
// password is ErrInvalidCredentials, the service's own limit
// *ErrTooManyAttempts, anything else the mail server being unavailable.
func signInRefusal(ctx context.Context, err error) error {
	var tooMany *identity.TooManyAttemptsError
	switch {
	case errors.Is(err, identity.ErrInvalidGrant):
		return ErrInvalidCredentials
	case errors.As(err, &tooMany):
		return &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		return &imap.ErrUnavailable{Err: err}
	}
}

// asIMAPFailure is a failed trade as an IMAP login check reports it, for the
// callers that tell a refused login from an unreachable server that way.
func asIMAPFailure(err error) error {
	if errors.Is(err, identity.ErrInvalidGrant) {
		return &imap.ErrReauthRequired{Err: err}
	}
	return &imap.ErrUnavailable{Err: err}
}

// sealIdentityRefresh seals a grant's refresh token for account accountID.
func (s *service) sealIdentityRefresh(accountID string, g identity.Grant) ([]byte, error) {
	sealed, err := s.keys.Seal([]byte(g.RefreshToken), IdentityRefreshColumn.AD(accountID))
	if err != nil {
		return nil, fmt.Errorf("encrypt identity refresh token: %w", err)
	}
	return sealed, nil
}

// storeIdentityGrant makes account an eigenpost account holding g's session,
// deleting any stored password, then closes its connections, which hold the
// old sign-in, keeps g's access token and ends the session it held before. On
// failure g's session is ended, since nothing holds it.
func (s *service) storeIdentityGrant(ctx context.Context, userID string, account MailAccount, g identity.Grant) error {
	sealed, err := s.sealIdentityRefresh(account.ID, g)
	if err == nil {
		err = s.store.SwitchMailAccountToIdentity(ctx, userID, account.ID, sealed, g.SessionID, nil)
	}
	if err != nil {
		s.revokeSession(ctx, account.ID, g.SessionID, "its sign-in couldn't be stored")
		return err
	}
	s.closeAccountConnections(ctx, account.ID)
	s.identity.Keep(account.ID, g)
	if account.SignsInWithTokens() && account.IdentitySessionID != g.SessionID {
		s.revokeSession(ctx, account.ID, account.IdentitySessionID, "the account signed in again")
	}
	slog.Default().InfoContext(ctx, "auth: the account signs in with tokens from the bundled server", "accountID", account.ID, "was", signInKindOrDefault(account.SignInKind))
	return nil
}

// revokeSession ends an identity session nothing holds any more. A failure is
// logged: the session lapses unused within 30 days anyway.
func (s *service) revokeSession(ctx context.Context, accountID, sessionID, why string) {
	if s.identity == nil || sessionID == "" {
		return
	}
	if err := s.identity.Revoke(context.WithoutCancel(ctx), sessionID); err != nil {
		slog.Default().WarnContext(ctx, "auth: ending an identity session failed", "accountID", accountID, "why", why, "error", err)
	}
}

// switchToPassword makes an eigenpost account a password account again with
// password, which its mail server just accepted, for when the identity
// service is no longer set up. The SMTP password is stored too where SMTP
// signs in as the same mailbox.
func (s *service) switchToPassword(ctx context.Context, userID string, account MailAccount, password string) error {
	update := MailAccount{}
	var err error
	if update.IMAPSecretEncrypted, err = s.keys.Seal([]byte(password), IMAPSecretColumn.AD(account.ID)); err != nil {
		return fmt.Errorf("encrypt imap secret: %w", err)
	}
	if account.SMTPUsername != nil && *account.SMTPUsername == account.IMAPUsername {
		if update.SMTPSecretEncrypted, err = s.keys.Seal([]byte(password), SMTPSecretColumn.AD(account.ID)); err != nil {
			return fmt.Errorf("encrypt smtp secret: %w", err)
		}
	}
	if err := s.store.SwitchMailAccountToPassword(ctx, userID, account.ID, update); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: the account keeps its password again; the bundled server's identity service isn't set up", "accountID", account.ID)
	s.closeAccountConnections(ctx, account.ID)
	return nil
}

// signInAgain signs account in with password, just set for its mailbox on the
// bundled server as its administrator: a new session when it signs in with
// tokens (the mail server ended the old ones), else the stored password,
// which no longer works.
func (s *service) signInAgain(ctx context.Context, userID string, account MailAccount, password string) error {
	switch {
	case s.identityFor(account):
		g, err := s.tradePassword(ctx, account.IMAPUsername, password)
		if err != nil {
			return err
		}
		return s.storeIdentityGrant(ctx, userID, account, g)
	case account.SignsInWithTokens():
		return s.switchToPassword(ctx, userID, account, password)
	default:
		return s.refreshPassword(ctx, userID, account, account.IMAPUsername, password, false)
	}
}
