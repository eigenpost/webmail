package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// A person whose factors the bundled server keeps proves themselves before a
// sensitive change with those factors, checked by the mail server: an
// authenticator or recovery code, or one of their passkeys. Eigenpost no
// longer holds anything to check them against.

// passkeyCheckLifetime is how long a started passkey check waits, as long as
// the mail server keeps its token.
const passkeyCheckLifetime = 5 * time.Minute

type passkeyKey struct {
	userID string
	action VerifyAction
}

// passkeyCheck is a passkey check started at the mail server, waiting for the
// browser's assertion.
type passkeyCheck struct {
	token   string // the mail server's verify token; never logged
	origin  string
	expires time.Time
}

func (v *verifications) addPasskey(key passkeyKey, c passkeyCheck, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.passkeys == nil {
		v.passkeys = make(map[passkeyKey]passkeyCheck)
	}
	for k, old := range v.passkeys {
		if !old.expires.After(now) {
			delete(v.passkeys, k)
		}
	}
	v.passkeys[key] = c
}

// passkey returns the check waiting for key. It stays until it expires or
// is used: a wrong assertion may be tried again, as the mail server allows.
func (v *verifications) passkey(key passkeyKey, now time.Time) (passkeyCheck, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	c, ok := v.passkeys[key]
	if !ok || !c.expires.After(now) {
		delete(v.passkeys, key)
		return passkeyCheck{}, false
	}
	return c, true
}

func (v *verifications) usePasskey(key passkeyKey) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.passkeys, key)
}

// factorMethods reports whether userID can verify action with an
// authenticator (or recovery) code and with a passkey. For a mailbox whose
// factors the bundled server keeps, the server's list decides; when it can't
// be read, an action other ways prove goes without them (logged), and
// managing the factors fails.
func (s *service) factorMethods(ctx context.Context, userID string, action VerifyAction) (authenticator, passkey bool, _ error) {
	account, err := s.factorAccount(ctx, userID)
	if errors.Is(err, ErrFactorsNotOnServer) {
		_, authenticator, err := s.activeTwoFactor(ctx, userID)
		return authenticator, false, err
	}
	if err != nil {
		return false, false, err
	}
	list, err := s.identity.ListFactors(ctx, userID, account.ID)
	if err != nil {
		if action == ActionTwoFactorManage {
			return false, false, identityUnavailable(err)
		}
		slog.Default().WarnContext(ctx, "auth: reading the mail server's factors failed; offering the other ways to verify", "accountID", account.ID, "error", err)
		return false, false, nil
	}
	for _, f := range list.Factors {
		switch f.Type {
		case identity.MethodTOTP:
			authenticator = true
		case identity.MethodPasskey:
			passkey = true
		}
	}
	// Recovery codes count as an authenticator code, even for a person with
	// passkeys alone.
	if len(list.Factors) > 0 && list.RecoveryCodesLeft > 0 {
		authenticator = true
	}
	return authenticator, passkey, nil
}

// serverHasFactor reports whether the bundled server keeps a second factor
// for user's primary mailbox. A failure to find out answers no and is logged.
func (s *service) serverHasFactor(ctx context.Context, user User) bool {
	if s.identity == nil || user.SecondFactorSetup {
		return false
	}
	account, err := s.factorAccount(ctx, user.ID)
	if err != nil {
		if !errors.Is(err, ErrFactorsNotOnServer) {
			slog.Default().WarnContext(ctx, "auth: finding where the second factor is kept failed", "userID", user.ID, "error", err)
		}
		return false
	}
	list, err := s.identity.ListFactors(ctx, user.ID, account.ID)
	if err != nil {
		slog.Default().InfoContext(ctx, "auth: reading the mail server's factors failed", "accountID", account.ID, "error", err)
		return false
	}
	return len(list.Factors) > 0
}

// verifyFactor checks req, an authenticator code or a passkey: at the mail
// server when it keeps the person's factors, else against Eigenpost's own
// authenticator.
func (s *service) verifyFactor(ctx context.Context, userID string, req VerifyRequest, proof TwoFactorProof) error {
	account, err := s.factorAccount(ctx, userID)
	if err == nil {
		return s.verifyAtServer(ctx, userID, account, req)
	}
	if !errors.Is(err, ErrFactorsNotOnServer) {
		return err
	}
	if req.Method != MethodAuthenticator {
		return ErrMethodNotAllowed
	}
	cred, _, err := s.activeTwoFactor(ctx, userID)
	if err != nil {
		return err
	}
	return s.requireTwoFactorCode(ctx, userID, cred, proof)
}

// verifyAtServer has the mail server check req, under the two-factor limit
// as Eigenpost's own codes are; the server counts wrong answers too.
func (s *service) verifyAtServer(ctx context.Context, userID string, account MailAccount, req VerifyRequest) error {
	key := passkeyKey{userID, req.Action}
	check := identity.FactorCheck{ClientIP: req.ClientIP}
	if req.Method == MethodPasskey {
		started, ok := s.verifications.passkey(key, s.now())
		if !ok {
			return ErrPasskeyRefused
		}
		check.VerifyToken, check.Assertion, check.Origin = started.token, json.RawMessage(req.Secret), started.origin
	} else {
		check.Code = strings.TrimSpace(req.Secret)
	}
	subject := account.IMAPUsername
	attempt, wait, ok := s.twoFactorLimit.Acquire(addressKey(subject), ipKey(req.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "two-factor", subject, wait)
	}
	err := s.identity.VerifyFactor(ctx, userID, account.ID, check)
	var tooMany *identity.TooManyAttemptsError
	switch {
	case err == nil:
		attempt.Release()
		s.twoFactorLimit.Reset(addressKey(subject))
		if req.Method == MethodPasskey {
			s.verifications.usePasskey(key)
		}
		return nil
	case errors.Is(err, identity.ErrInvalidCode):
		return ErrInvalidCode
	case errors.Is(err, identity.ErrInvalidCredential):
		return ErrPasskeyRefused
	case errors.As(err, &tooMany):
		return s.tooManyAttempts(ctx, "mail server", subject, tooMany.RetryAfter)
	default:
		attempt.Release()
		return identityUnavailable(err)
	}
}

// VerifyPasskeyOptions implements Service.VerifyPasskeyOptions.
func (s *service) VerifyPasskeyOptions(ctx context.Context, userID string, action VerifyAction, origin string) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allowed := false
	for _, m := range actionMethods[action] {
		allowed = allowed || m == MethodPasskey
	}
	if !allowed {
		return nil, ErrMethodNotAllowed
	}
	account, err := s.factorAccount(ctx, userID)
	if errors.Is(err, ErrFactorsNotOnServer) {
		return nil, ErrNoPasskey
	}
	if err != nil {
		return nil, err
	}
	rpID, ok := relyingParty(origin)
	if !ok {
		return nil, ErrNoPasskey
	}
	started, err := s.identity.BeginVerify(ctx, userID, account.ID, rpID, origin)
	if errors.Is(err, identity.ErrNoPasskey) {
		return nil, ErrNoPasskey
	}
	if err != nil {
		return nil, identityUnavailable(err)
	}
	s.verifications.addPasskey(passkeyKey{userID, action}, passkeyCheck{token: started.Token, origin: origin, expires: s.now().Add(passkeyCheckLifetime)}, s.now())
	return started.Options, nil
}

// identityUnavailable is the mail server's identity service failing a check:
// answered as the mail server being unreachable.
func identityUnavailable(err error) error {
	return &imap.ErrUnavailable{Err: fmt.Errorf("auth: the mail server's identity service: %w", err)}
}
