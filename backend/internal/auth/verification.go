package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/netip"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// VerifyAction is what a verification is for. A grant works for one action only.
type VerifyAction string

// The actions that need verifying first.
const (
	ActionChangePassword  VerifyAction = "change_password"
	ActionChangeRecovery  VerifyAction = "change_recovery"
	ActionTwoFactorOn     VerifyAction = "two_factor_on"
	ActionTwoFactorManage VerifyAction = "two_factor_manage"
	ActionAppPassword     VerifyAction = "app_password"
)

// VerifyMethod is how someone proves who they are.
type VerifyMethod string

// The ways to verify.
const (
	MethodPassword      VerifyMethod = "password"
	MethodEmail         VerifyMethod = "email"
	MethodAuthenticator VerifyMethod = "authenticator"
	// MethodPasskey is a passkey the mail server keeps, for a mailbox whose
	// factors are the bundled server's.
	MethodPasskey VerifyMethod = "passkey"
)

var (
	// ErrVerificationRequired means an action came without a valid grant.
	ErrVerificationRequired = errors.New("auth: verification required")
	// ErrPasswordNeeded means Eigenpost's copy of the password is out of date, so
	// only the password itself can change it.
	ErrPasswordNeeded = errors.New("auth: verify with the password")
	// ErrNoRecoveryAddress means there's nowhere safe to send a code.
	ErrNoRecoveryAddress = errors.New("auth: no confirmed recovery address")
	// ErrMethodNotAllowed means this way of verifying can't be used for this action.
	ErrMethodNotAllowed = errors.New("auth: this method can't verify this action")
)

const (
	grantLifetime = 5 * time.Minute
	codeLifetime  = 10 * time.Minute
	codeMaxTries  = 5
)

// sendCodeLimit counts every code mailed, so nobody floods a recovery mailbox.
var sendCodeLimit = config.Limit{Attempts: 5, Window: 15 * time.Minute}

// actionMethods is how each action may be verified. Removing the stronger
// factor takes that factor: an emailed code can't turn two-factor off.
var actionMethods = map[VerifyAction][]VerifyMethod{
	ActionChangePassword:  {MethodPassword, MethodEmail, MethodAuthenticator, MethodPasskey},
	ActionChangeRecovery:  {MethodPassword, MethodEmail, MethodAuthenticator, MethodPasskey},
	ActionTwoFactorOn:     {MethodPassword, MethodEmail},
	ActionTwoFactorManage: {MethodAuthenticator, MethodPasskey},
	ActionAppPassword:     {MethodPassword, MethodEmail, MethodAuthenticator, MethodPasskey},
}

// VerifyOptions is how this person can verify this action.
type VerifyOptions struct {
	Methods []VerifyMethod
	// RecoveryAddress is masked, "" for none.
	RecoveryAddress string
}

// VerifyRequest is one attempt to verify.
type VerifyRequest struct {
	Action   VerifyAction
	Method   VerifyMethod
	Secret   string // never logged
	ClientIP netip.Addr
}

// grant is a passed verification waiting for its action. Grants and codes are
// kept in memory: they live for minutes, and a restart only asks someone to verify again.
type grant struct {
	userID string
	action VerifyAction
	// password is the verified password, encrypted, when that was the method.
	password []byte
	expires  time.Time
}

type emailCode struct {
	hash    [32]byte
	expires time.Time
	tries   int
}

// verifications holds what is waiting. The zero value is ready to use.
type verifications struct {
	mu     sync.Mutex
	grants map[string]grant
	codes  map[string]emailCode
	// passkeys are the passkey checks started at the mail server, by person
	// and action.
	passkeys map[passkeyKey]passkeyCheck
}

func (v *verifications) addGrant(token string, g grant, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.grants == nil {
		v.grants = make(map[string]grant)
	}
	for t, old := range v.grants {
		if !old.expires.After(now) {
			delete(v.grants, t)
		}
	}
	v.grants[token] = g
}

func (v *verifications) peek(token, userID string, action VerifyAction, now time.Time) (grant, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	g, ok := v.grants[token]
	if !ok || g.userID != userID || g.action != action || !g.expires.After(now) {
		return grant{}, false
	}
	return g, true
}

func (v *verifications) use(token string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.grants, token)
}

func (v *verifications) setCode(userID string, code emailCode) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.codes == nil {
		v.codes = make(map[string]emailCode)
	}
	v.codes[userID] = code
}

// checkCode reports whether code is right. A right code is used up, and so is
// one that has had too many wrong guesses.
func (v *verifications) checkCode(userID, code string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	stored, ok := v.codes[userID]
	if !ok || !stored.expires.After(now) {
		delete(v.codes, userID)
		return false
	}
	got := sha256.Sum256([]byte(code))
	if subtle.ConstantTimeCompare(got[:], stored.hash[:]) == 1 {
		delete(v.codes, userID)
		return true
	}
	stored.tries++
	if stored.tries >= codeMaxTries {
		delete(v.codes, userID)
		return false
	}
	v.codes[userID] = stored
	return false
}

// VerificationOptions implements Service.VerificationOptions.
func (s *service) VerificationOptions(ctx context.Context, userID string, action VerifyAction) (VerifyOptions, error) {
	allowed, ok := actionMethods[action]
	if !ok {
		return VerifyOptions{}, ErrMethodNotAllowed
	}
	var options VerifyOptions
	recovery, hasRecovery, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		return VerifyOptions{}, fmt.Errorf("auth: verification options: %w", err)
	}
	if hasRecovery {
		options.RecoveryAddress = MaskAddress(recovery)
	}
	hasAuthenticator, hasPasskey, err := s.factorMethods(ctx, userID, action)
	if err != nil {
		return VerifyOptions{}, err
	}
	for _, method := range allowed {
		switch {
		case method == MethodEmail && (!hasRecovery || !s.mailOn()):
		case method == MethodAuthenticator && !hasAuthenticator:
		case method == MethodPasskey && !hasPasskey:
		default:
			options.Methods = append(options.Methods, method)
		}
	}
	return options, nil
}

func (s *service) activeTwoFactor(ctx context.Context, userID string) (TwoFactorCredential, bool, error) {
	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return TwoFactorCredential{}, false, fmt.Errorf("auth: verification: %w", err)
	}
	return cred, ok && len(cred.TOTPSecretEncrypted) > 0, nil
}

// SendVerificationCode implements Service.SendVerificationCode.
func (s *service) SendVerificationCode(ctx context.Context, userID string, clientIP netip.Addr) error {
	if !s.mailOn() {
		return ErrSystemMailOff
	}
	recovery, ok, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: send code: %w", err)
	}
	if !ok {
		return ErrNoRecoveryAddress
	}
	if _, wait, ok := s.sendCodeLimit.Acquire("user:"+userID, ipKey(clientIP)); !ok {
		return s.tooManyAttempts(ctx, "verification code", "", wait)
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return fmt.Errorf("auth: send code: %w", err)
	}
	code := fmt.Sprintf("%06d", n.Int64())
	s.verifications.setCode(userID, emailCode{hash: sha256.Sum256([]byte(code)), expires: s.now().Add(codeLifetime)})
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: send code: %w", err)
	}
	msg := verificationCodeMessage(s.personLanguage(ctx, userID, user.SignInSubject()), code)
	msg.Account = user.SignInSubject()
	return s.mailer.SendSystemMail(ctx, recovery, msg)
}

// Verify implements Service.Verify.
func (s *service) Verify(ctx context.Context, userID string, req VerifyRequest) (string, error) {
	options, err := s.VerificationOptions(ctx, userID, req.Action)
	if err != nil {
		return "", err
	}
	usable := false
	for _, method := range options.Methods {
		usable = usable || method == req.Method
	}
	if !usable {
		return "", ErrMethodNotAllowed
	}

	g := grant{userID: userID, action: req.Action, expires: s.now().Add(grantLifetime)}
	proof := TwoFactorProof{Password: req.Secret, Code: req.Secret, ClientIP: req.ClientIP}
	switch req.Method {
	case MethodPassword:
		if err := s.requirePassword(ctx, userID, proof); err != nil {
			return "", err
		}
		if g.password, err = s.keys.Seal([]byte(req.Secret), grantAD(userID)); err != nil {
			return "", fmt.Errorf("auth: verify: %w", err)
		}
	case MethodAuthenticator, MethodPasskey:
		if err := s.verifyFactor(ctx, userID, req, proof); err != nil {
			return "", err
		}
	case MethodEmail:
		attempt, wait, ok := s.twoFactorLimit.Acquire("user:"+userID, ipKey(req.ClientIP))
		if !ok {
			return "", s.tooManyAttempts(ctx, "verification code", "", wait)
		}
		if !s.verifications.checkCode(userID, req.Secret, s.now()) {
			return "", ErrInvalidCode // A failure: the attempt stays counted.
		}
		attempt.Release()
	}

	token, err := newLinkToken()
	if err != nil {
		return "", err
	}
	s.verifications.addGrant(token, g, s.now())
	slog.Default().InfoContext(ctx, "auth: verified", "event", "verified", "userID", userID, "action", req.Action, "method", req.Method, "clientIP", req.ClientIP)
	return token, nil
}

// WithGrant implements Service.WithGrant.
func (s *service) WithGrant(ctx context.Context, userID, token string, action VerifyAction, do func(ctx context.Context) error) error {
	if _, err := s.requireGrant(token, userID, action); err != nil {
		return err
	}
	if err := do(ctx); err != nil {
		return err
	}
	s.verifications.use(token)
	return nil
}

// requireGrant returns the waiting grant, leaving it usable until the action works.
func (s *service) requireGrant(token, userID string, action VerifyAction) (grant, error) {
	g, ok := s.verifications.peek(token, userID, action, s.now())
	if !ok {
		return grant{}, ErrVerificationRequired
	}
	return g, nil
}
