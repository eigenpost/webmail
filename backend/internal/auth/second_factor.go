package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// A mailbox on the bundled server signed in with tokens keeps its second
// factor at the mail server, which then guards every way in, not only
// Eigenpost's sign-in: authenticator apps, passkeys and recovery codes. Eigenpost
// passes the factor step through, signs in with a passkey alone, and keeps a
// person whose domain requires a factor at the setup until they have one.

// PasskeyChallenge starts a sign-in with a passkey alone.
type PasskeyChallenge struct {
	// Options are the WebAuthn request options, for the browser as they are.
	Options json.RawMessage
	// Token is handed back with the passkey, once, within 5 minutes.
	Token string // never logged
}

// PasskeyLogin is a sign-in with a passkey alone.
type PasskeyLogin struct {
	Token   string // the PasskeyChallenge's; never logged
	Passkey json.RawMessage
	// Origin is the page signing in, the one the challenge was made for.
	Origin   string
	ClientIP netip.Addr
	// Host is as for LoginRequest.
	Host string
}

// relyingParty returns the WebAuthn relying party of a page at origin: its
// host, without the port. ok is false for anything but an http or https
// origin.
func relyingParty(origin string) (string, bool) {
	if origin == "" {
		return "", false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		return "", false
	}
	return strings.ToLower(u.Hostname()), true
}

// sixDigits is an authenticator code; anything else at the factor step is a
// recovery code.
var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

// completeServerFactor finishes a sign-in at the bundled server's own second
// factor, then stores it as signing in with the password does.
func (s *service) completeServerFactor(ctx context.Context, pendingLoginToken string, p *serverFactor, answer factorAnswer, clientIP netip.Addr) (_ LoginResult, wrongCode bool, _ error) {
	// The rules are checked again: the address may have been blocked between
	// the password and the factor.
	if !s.signInAllowed(ctx, p.addr, "") {
		s.consumePendingLogin(pendingLoginToken)
		slog.Default().InfoContext(ctx, "auth: two-factor login refused: the rules do not let the address sign in", "domain", domainOf(p.addr))
		return LoginResult{}, false, ErrInvalidCredentials
	}
	req := identity.FactorRequest{FactorToken: p.factorToken, Origin: p.origin, ClientIP: clientIP}
	switch {
	case answer.passkey != nil:
		req.Method, req.Assertion = identity.MethodPasskey, answer.passkey
	case answer.email:
		req.Method, req.Code = identity.MethodEmail, strings.TrimSpace(answer.code)
	default:
		code := strings.TrimSpace(answer.code)
		req.Method, req.Code = identity.MethodRecovery, code
		if sixDigits.MatchString(code) {
			req.Method = identity.MethodTOTP
		}
	}
	g, err := s.identity.FactorGrant(ctx, req)
	if err != nil {
		var tooMany *identity.TooManyAttemptsError
		switch {
		case errors.Is(err, identity.ErrFactor):
			// The factor token survives a wrong code, until the mail server
			// ends it after too many.
			return LoginResult{}, true, ErrInvalidCredentials
		case errors.Is(err, identity.ErrInvalidGrant):
			// The factor token is gone (expired, used, or ended after too
			// many wrong codes), or the mailbox was disabled meanwhile.
			s.consumePendingLogin(pendingLoginToken)
			slog.Default().InfoContext(ctx, "auth: two-factor login refused: the mail server ended the sign-in", "domain", domainOf(p.addr), "error", err)
			return LoginResult{}, false, ErrInvalidCredentials
		case errors.As(err, &tooMany):
			s.consumePendingLogin(pendingLoginToken)
			return LoginResult{}, false, &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
		case ctx.Err() != nil:
			return LoginResult{}, false, ctx.Err()
		default:
			return LoginResult{}, false, &imap.ErrUnavailable{Err: err}
		}
	}
	s.consumePendingLogin(pendingLoginToken)
	user, err := s.recordSignIn(ctx, p.addr, p.target, "", &g)
	if err != nil {
		return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: %w", err)
	}
	s.fillSieve(ctx, user.ID, user.PrimaryAccountID, p.addr)
	result, err := s.finish(ctx, user, true)
	return result, false, err
}

// SendTwoFactorEmail implements Service.SendTwoFactorEmail. Sending counts
// against no limit here: the mail server sends a few codes a minute and an
// hour at most, and a code proves nothing until it is typed back, which the
// two-factor limit counts.
func (s *service) SendTwoFactorEmail(ctx context.Context, pendingLoginToken string, clientIP netip.Addr) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pending, ok := s.lookupPendingLogin(pendingLoginToken)
	if !ok || pending.server == nil || !pending.server.email || s.identity == nil {
		return ErrInvalidCredentials
	}
	err := s.identity.SendFactorEmail(ctx, pending.server.factorToken, clientIP)
	var tooManyCodes *identity.TooManyCodesError
	var tooMany *identity.TooManyAttemptsError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooManyCodes):
		// The sign-in goes on: a code sent before still works.
		return &ErrTooManyAttempts{RetryAfter: tooManyCodes.RetryAfter}
	case errors.As(err, &tooMany):
		return &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
	case errors.Is(err, identity.ErrInvalidGrant):
		// The mail server ended the sign-in: it starts again.
		s.consumePendingLogin(pendingLoginToken)
		slog.Default().InfoContext(ctx, "auth: mailing a sign-in code refused: the mail server ended the sign-in", "domain", domainOf(pending.server.addr), "error", err)
		return ErrInvalidCredentials
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		return &imap.ErrUnavailable{Err: err}
	}
}

// PasskeysAvailable implements Service.PasskeysAvailable.
func (s *service) PasskeysAvailable() bool {
	return s.identity != nil
}

// PasskeyOptions implements Service.PasskeyOptions.
func (s *service) PasskeyOptions(ctx context.Context, origin string) (PasskeyChallenge, error) {
	rpID, ok := relyingParty(origin)
	if s.identity == nil || !ok {
		return PasskeyChallenge{}, ErrPasskeysOff
	}
	c, err := s.identity.PasskeyOptions(ctx, rpID, origin)
	if err != nil {
		var tooMany *identity.TooManyAttemptsError
		switch {
		case errors.As(err, &tooMany):
			return PasskeyChallenge{}, &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
		case errors.Is(err, identity.ErrInvalidRequest):
			// The page's origin isn't one the mail server takes passkeys at.
			return PasskeyChallenge{}, ErrPasskeysOff
		case ctx.Err() != nil:
			return PasskeyChallenge{}, ctx.Err()
		default:
			return PasskeyChallenge{}, &imap.ErrUnavailable{Err: err}
		}
	}
	return PasskeyChallenge{Options: c.Options, Token: c.Token}, nil
}

// PasskeyLogin implements Service.PasskeyLogin.
func (s *service) PasskeyLogin(ctx context.Context, req PasskeyLogin) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}
	if s.identity == nil {
		return LoginResult{}, ErrInvalidCredentials
	}
	// Who signs in is known only once the mail server accepted the passkey,
	// so the client is counted first; the address after.
	attempt, wait, ok := s.signInLimit.Acquire(ipKey(req.ClientIP))
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", "", wait)
	}
	client := SignInClientFrom(ctx)
	g, err := s.identity.PasskeyGrant(ctx, identity.PasskeyRequest{
		Token: req.Token, Assertion: req.Passkey, Origin: req.Origin,
		ClientIP: client.Address, UserAgent: client.UserAgent,
	})
	if err != nil {
		err = signInRefusal(ctx, err)
		if errors.Is(err, ErrInvalidCredentials) {
			slog.Default().InfoContext(ctx, "auth: sign-in failed", "event", "sign_in_failed", "method", "passkey", "clientIP", req.ClientIP)
		} else {
			attempt.Release()
		}
		return LoginResult{}, err
	}

	addr, err := config.NormalizeAddress(g.Email)
	if err != nil {
		s.revokeSession(ctx, "", g.SessionID, "the passkey's mailbox has no usable address")
		return LoginResult{}, ErrInvalidCredentials
	}
	if err := s.checkSignInAddress(ctx, addr, req.Host); err != nil {
		s.revokeSession(ctx, "", g.SessionID, "the mailbox signs in at another address")
		if !errors.As(err, new(*ErrWrongAddress)) {
			attempt.Release()
		}
		return LoginResult{}, err
	}
	if !s.signInAllowed(ctx, addr, "") {
		s.revokeSession(ctx, "", g.SessionID, "the rules do not let the address sign in")
		slog.Default().InfoContext(ctx, "auth: login refused: the rules do not let the address sign in", "domain", domainOf(addr))
		return LoginResult{}, ErrInvalidCredentials
	}
	target, err := s.signInTarget(ctx, addr)
	if err == nil && !s.identityHost(target.imap.host) {
		err = ErrInvalidCredentials
		slog.Default().InfoContext(ctx, "auth: login refused: the passkey's mailbox isn't read from the bundled server here", "domain", domainOf(addr))
	}
	if err != nil {
		s.revokeSession(ctx, "", g.SessionID, "the sign-in can't be stored")
		if !errors.Is(err, ErrInvalidCredentials) {
			// The database failed, not the person.
			attempt.Release()
		}
		return LoginResult{}, err
	}
	attempt.Release()
	s.signInLimit.Reset(addressKey(addr))

	user, err := s.recordSignIn(ctx, addr, target, "", &g)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: passkey login: %w", err)
	}
	s.fillSieve(ctx, user.ID, user.PrimaryAccountID, addr)
	return s.finish(ctx, user, true)
}

// factorAccount returns userID's primary account when the bundled server
// keeps its second factor, else ErrFactorsNotOnServer.
func (s *service) factorAccount(ctx context.Context, userID string) (MailAccount, error) {
	if s.identity == nil {
		return MailAccount{}, ErrFactorsNotOnServer
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return MailAccount{}, fmt.Errorf("auth: second factor: %w", err)
	}
	account, err := s.store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
	if err != nil {
		return MailAccount{}, fmt.Errorf("auth: second factor: %w", err)
	}
	if !account.SignsInWithTokens() {
		return MailAccount{}, ErrFactorsNotOnServer
	}
	return account, nil
}

// SecondFactorAccount implements Service.SecondFactorAccount.
func (s *service) SecondFactorAccount(ctx context.Context, userID string) (MailAccount, error) {
	if err := ctx.Err(); err != nil {
		return MailAccount{}, err
	}
	return s.factorAccount(ctx, userID)
}

// SecondFactorSetup implements Service.SecondFactorSetup.
func (s *service) SecondFactorSetup(ctx context.Context, userID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("auth: second factor: %w", err)
	}
	return s.secondFactorSetup(ctx, user), nil
}

// serverKeepsFactors is ErrManagedByServer when userID's second factor is the
// bundled server's, so Eigenpost's own two-factor routes don't apply.
func (s *service) serverKeepsFactors(ctx context.Context, userID string) error {
	_, err := s.factorAccount(ctx, userID)
	switch {
	case err == nil:
		return ErrManagedByServer
	case errors.Is(err, ErrFactorsNotOnServer):
		return nil
	default:
		return err
	}
}

// secondFactorSetup reports whether user must set up a second factor before
// anything else: the primary mailbox's tokens work only for that. A failure
// to find out answers no and is logged: the mail server refuses such tokens
// on every mail protocol anyway, so nothing is reached through it.
func (s *service) secondFactorSetup(ctx context.Context, user User) bool {
	if s.identity == nil || user.PrimaryAccountID == "" {
		return false
	}
	account, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: reading the primary account for the second factor failed", "userID", user.ID, "error", err)
		return false
	}
	if !account.SignsInWithTokens() {
		return false
	}
	setup, err := s.identity.SetupRequired(ctx, user.ID, account.ID)
	if err != nil {
		slog.Default().InfoContext(ctx, "auth: asking the mail server whether a second factor must be set up failed", "accountID", account.ID, "error", err)
		return false
	}
	return setup
}

// moveTwoFactor moves user's own authenticator and unused recovery codes,
// kept by Eigenpost from before, to the bundled server when their primary
// mailbox is on it, then deletes them here: the same app and codes keep
// working, now at the mail server. A failure is logged and tried again at the
// next sign-in; it never stops this one.
func (s *service) moveTwoFactor(ctx context.Context, user User) {
	if s.identity == nil {
		return
	}
	cred, ok, err := s.store.GetTwoFactorCredential(ctx, user.ID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: moving two-factor: reading it failed", "userID", user.ID, "error", err)
		return
	}
	if !ok || len(cred.TOTPSecretEncrypted) == 0 {
		return
	}
	account, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: moving two-factor: reading the primary account failed", "userID", user.ID, "error", err)
		return
	}
	if !account.SignsInWithTokens() {
		return
	}
	secret, err := s.keys.Open(cred.TOTPSecretEncrypted, TOTPSecretColumn.AD(user.ID))
	if err != nil {
		slog.Default().ErrorContext(ctx, "auth: moving two-factor: the secret doesn't open", "userID", user.ID, "error", err)
		return
	}
	codes, err := s.store.ListRecoveryCodes(ctx, user.ID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: moving two-factor: reading the recovery codes failed", "userID", user.ID, "error", err)
		return
	}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		if !c.Consumed {
			hashes = append(hashes, hex.EncodeToString(c.CodeHash))
		}
	}
	err = s.identity.ImportFactor(ctx, user.ID, account.ID, string(secret), hashes)
	switch {
	case err == nil:
		slog.Default().InfoContext(ctx, "auth: two-factor moved to the mail server", "userID", user.ID, "accountID", account.ID, "recoveryCodes", len(hashes))
	case errors.Is(err, identity.ErrExists):
		// The mail server has factors of its own already, which are what
		// sign-in asks for: the copy here is never used again.
		slog.Default().InfoContext(ctx, "auth: the mail server keeps its own second factor; Eigenpost's is deleted", "userID", user.ID, "accountID", account.ID)
	default:
		slog.Default().WarnContext(ctx, "auth: moving two-factor to the mail server failed; tried again at the next sign-in", "userID", user.ID, "accountID", account.ID, "error", err)
		return
	}
	if err := s.store.DeleteTwoFactorCredential(ctx, user.ID); err != nil {
		slog.Default().WarnContext(ctx, "auth: two-factor moved, but deleting Eigenpost's copy failed; tried again at the next sign-in", "userID", user.ID, "error", err)
	}
}

// checkPasswordAtIdentity checks password for a mailbox on the bundled
// server, where it works only at the identity service once the domain
// requires a second factor. A right one answers with tokens, whose session is
// ended at once, or asks for the factor, which is left to lapse.
func (s *service) checkPasswordAtIdentity(ctx context.Context, subject string, target signIn, password string) error {
	g, err := s.tradePassword(ctx, target.imap.username, password)
	var needFactor *identity.FactorRequiredError
	switch {
	case err == nil:
		s.revokeSession(ctx, target.primary.ID, g.SessionID, "it only checked the password")
		return nil
	case errors.As(err, &needFactor):
		return nil
	}
	err = signInRefusal(ctx, err)
	if errors.Is(err, ErrInvalidCredentials) {
		slog.Default().InfoContext(ctx, "auth: two-factor proof refused: the identity service did not accept the password", "domain", domainOf(subject))
	}
	return err
}

// SignOutMailbox implements Service.SignOutMailbox.
func (s *service) SignOutMailbox(ctx context.Context, adminUserID, mailbox string) error {
	if err := s.RequireAdministrator(ctx, adminUserID); err != nil {
		return err
	}
	log := slog.Default().With("event", "sign_out_mailbox", "domain", domainOf(mailbox), "by", adminUserID)
	s.signOutHolders(context.WithoutCancel(ctx), log, strings.ToLower(mailbox))
	return nil
}
