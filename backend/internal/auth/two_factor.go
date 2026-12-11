package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// pendingLogin is the ephemeral, in-memory record backing a
// PendingLoginToken (ErrTwoFactorRequired):
// it has no persisted entity -- it is a short-lived
// intermediate step between Login and CompleteTwoFactorLogin, not a Session
// and not something any other Store consumer needs to see, so it is kept
// in-process rather than added to the schema. This means a pending
// two-factor login does not survive a process restart -- an acceptable
// tradeoff given its intentionally short lifetime (pendingLoginTTL) and
// this project's existing single-process deployment model (mirroring how
// internal/imap's Session state is also single-process, not distributed).
type pendingLogin struct {
	// userID is "" for a first sign-in at the mail server's own factor: the
	// User is made once the factor is right.
	userID string
	// subject is the User's sign-in address (or legacy IMAP username): the
	// key its wrong codes are counted under.
	subject   string
	expiresAt time.Time
	// server is set when the mail server checks the factor, not Eigenpost.
	server *serverFactor
}

// serverFactor is a sign-in waiting for the bundled server's own second
// factor: the password was right, and nothing is stored until the factor is.
type serverFactor struct {
	factorToken string // never logged
	// origin is the page that signed in; the factor grant must name it again.
	origin string
	addr   string
	target signIn
	// email is whether the account has the emailed code among its factors.
	email bool
}

// pendingLoginTTL bounds how long a PendingLoginToken remains usable before
// CompleteTwoFactorLogin must reject it as expired.
const pendingLoginTTL = 5 * time.Minute

// beginPendingLogin records a new pending two-factor login for userID and
// returns its opaque token (ErrTwoFactorRequired.PendingLoginToken).
func (s *service) beginPendingLogin(userID, subject string) (string, error) {
	return s.addPendingLogin(pendingLogin{userID: userID, subject: subject})
}

func (s *service) addPendingLogin(p pendingLogin) (string, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return "", err
	}
	p.expiresAt = s.now().Add(pendingLoginTTL)

	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]pendingLogin)
	}
	s.pending[token] = p
	return token, nil
}

// beginServerFactor keeps a sign-in whose password the bundled server
// accepted and that needs the server's own second factor, and returns the
// answer asking for it. The factor token stays here, never with the client.
func (s *service) beginServerFactor(addr string, target signIn, origin string, need *identity.FactorRequiredError) error {
	if len(need.Factors) == 0 {
		// A code screen here could never succeed: say why at once.
		slog.Default().Warn("auth: login refused: no second factor of the account can be used from this address", "domain", domainOf(addr), "origin", origin)
		return ErrNoFactorHere
	}
	subject := addr
	if target.exists {
		subject = target.user.SignInSubject()
	}
	token, err := s.addPendingLogin(pendingLogin{
		userID:  target.user.ID,
		subject: subject,
		server:  &serverFactor{factorToken: need.FactorToken, origin: origin, addr: addr, target: target, email: slices.Contains(need.Factors, identity.MethodEmail)},
	})
	if err != nil {
		return fmt.Errorf("auth: login: %w", err)
	}
	factors := need.Factors
	if factors == nil {
		factors = []string{}
	}
	return &ErrTwoFactorRequired{PendingLoginToken: token, Factors: factors, Passkey: need.PasskeyOptions, EmailHint: need.EmailHint}
}

// factorAnswer is what a person gives at the second-factor step: a code, or a
// passkey's assertion.
type factorAnswer struct {
	code    string // never logged
	passkey json.RawMessage
	// email says code is the one the mail server mailed.
	email bool
}

// CompleteTwoFactorLogin implements Service.CompleteTwoFactorLogin:
// validates pendingLoginToken against the same in-memory
// pendingLogin map Login's ErrTwoFactorRequired branch populates
// (beginPendingLogin) -- no second, parallel pending-login mechanism -- then
// validates code as either a current TOTP code or an unused recovery code,
// and, on success, issues a Session exactly like Login's own
// session-issuance path (issueSession).
func (s *service) CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string, clientIP netip.Addr) (LoginResult, error) {
	return s.completeSecondFactor(ctx, pendingLoginToken, factorAnswer{code: code}, clientIP)
}

// CompleteTwoFactorPasskey implements Service.CompleteTwoFactorPasskey.
func (s *service) CompleteTwoFactorPasskey(ctx context.Context, pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (LoginResult, error) {
	if len(assertion) == 0 {
		return LoginResult{}, ErrInvalidCredentials
	}
	return s.completeSecondFactor(ctx, pendingLoginToken, factorAnswer{passkey: assertion}, clientIP)
}

// CompleteTwoFactorEmail implements Service.CompleteTwoFactorEmail.
func (s *service) CompleteTwoFactorEmail(ctx context.Context, pendingLoginToken, code string, clientIP netip.Addr) (LoginResult, error) {
	return s.completeSecondFactor(ctx, pendingLoginToken, factorAnswer{code: code, email: true}, clientIP)
}

func (s *service) completeSecondFactor(ctx context.Context, pendingLoginToken string, answer factorAnswer, clientIP netip.Addr) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	pending, ok := s.lookupPendingLogin(pendingLoginToken)
	if !ok {
		return LoginResult{}, ErrInvalidCredentials
	}
	// Over the limit, the pending sign-in ends: after the wait the person
	// signs in with the password again.
	attempt, wait, ok := s.twoFactorLimit.Acquire(addressKey(pending.subject), ipKey(clientIP))
	if !ok {
		s.consumePendingLogin(pendingLoginToken)
		return LoginResult{}, s.tooManyAttempts(ctx, "two-factor", pending.subject, wait)
	}
	var result LoginResult
	var wrongCode bool
	var err error
	switch {
	case pending.server != nil:
		result, wrongCode, err = s.completeServerFactor(ctx, pendingLoginToken, pending.server, answer, clientIP)
	case answer.passkey != nil, answer.email:
		// Eigenpost's own two-factor has no passkeys and mails no codes.
		wrongCode, err = true, ErrInvalidCredentials
	default:
		result, wrongCode, err = s.completeTwoFactorLogin(ctx, pendingLoginToken, pending.userID, answer.code)
	}
	if wrongCode {
		if pending.userID != "" {
			s.recordSignInAttempt(ctx, pending.userID, SignInTwoFactorFailed, "")
		}
	} else {
		attempt.Release()
	}
	if err == nil {
		s.twoFactorLimit.Reset(addressKey(pending.subject))
	}
	return result, err
}

// completeTwoFactorLogin is CompleteTwoFactorLogin after the failure limit;
// wrongCode reports a failure that counts against it.
func (s *service) completeTwoFactorLogin(ctx context.Context, pendingLoginToken, userID, code string) (_ LoginResult, wrongCode bool, _ error) {
	cred, hasCred, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil || !hasCred || len(cred.TOTPSecretEncrypted) == 0 {
		// The pending login was for a User whose Two-Factor Credential has
		// since been removed (e.g. an administrator's recovery action) --
		// no code can complete it.
		return LoginResult{}, false, ErrInvalidCredentials
	}

	// The rules are checked again: the User may have been blocked between
	// the password and the code.
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: %w", err)
	}
	if IsAdministratorsOnly(ctx) && !user.IsAdministrator {
		s.consumePendingLogin(pendingLoginToken)
		slog.Default().InfoContext(ctx, "auth: two-factor login refused: the admin app admits administrators only", "userID", userID)
		return LoginResult{}, false, ErrNotAdministrator
	}
	if subject := user.SignInSubject(); !s.signInAllowed(ctx, subject, "") {
		if err := s.signInUndecided(ctx, subject, ""); err != nil {
			// Not a final refusal: the code may be tried again once the
			// domains are known.
			slog.Default().WarnContext(ctx, "auth: two-factor login refused for now: the bundled server's domains aren't known yet", "domain", domainOf(subject))
			return LoginResult{}, false, err
		}
		s.consumePendingLogin(pendingLoginToken)
		slog.Default().InfoContext(ctx, "auth: two-factor login refused: the rules do not let the user sign in", "domain", domainOf(subject))
		return LoginResult{}, false, ErrInvalidCredentials
	}

	if s.verifyTOTPOrRecoveryCode(ctx, userID, cred, code) {
		s.consumePendingLogin(pendingLoginToken)
		// A mailbox on the bundled server keeps its factor there from now
		// on: this one moves over, unchanged.
		s.moveTwoFactor(ctx, user)
		result, err := s.signedIn(ctx, user)
		if err != nil {
			return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: %w", err)
		}
		return result, false, nil
	}

	return LoginResult{}, true, ErrInvalidCredentials
}

// lookupPendingLogin returns the still-valid (unexpired) pending login
// pendingLoginToken was issued for, without consuming it -- an incorrect
// code should not invalidate the token, letting the caller retry within
// pendingLoginTTL (and the two-factor limit).
func (s *service) lookupPendingLogin(token string) (pendingLogin, bool) {
	if token == "" {
		return pendingLogin{}, false
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()

	entry, ok := s.pending[token]
	if !ok {
		return pendingLogin{}, false
	}
	if !entry.expiresAt.After(s.now()) {
		delete(s.pending, token)
		return pendingLogin{}, false
	}
	return entry, true
}

// consumePendingLogin deletes token from the in-memory pending-login map --
// PendingLoginToken is single-use once a login successfully completes.
func (s *service) consumePendingLogin(token string) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	delete(s.pending, token)
}

// verifyTOTPOrRecoveryCode reports whether code is either a valid current
// TOTP code for userID's active credential, or an unused recovery code
// (which it consumes on match -- recovery codes are single-use).
func (s *service) verifyTOTPOrRecoveryCode(ctx context.Context, userID string, cred TwoFactorCredential, code string) bool {
	secret, err := s.keys.Open(cred.TOTPSecretEncrypted, TOTPSecretColumn.AD(userID))
	if err == nil && VerifyTOTPCode(string(secret), code) {
		return true
	}

	codes, err := s.store.ListRecoveryCodes(ctx, userID)
	if err != nil {
		return false
	}
	for _, rc := range codes {
		if rc.Consumed {
			continue
		}
		if VerifyRecoveryCode(code, rc.CodeHash) {
			if err := s.store.ConsumeRecoveryCode(ctx, userID, rc.ID); err != nil {
				return false
			}
			return true
		}
	}
	return false
}

// twoFactorAccountName resolves the display name (typically the primary
// Mail Account's IMAP username) embedded in a person's TOTP provisioning
// URI (totp.go's GenerateTOTPSecret doc comment), so an authenticator app
// shows something recognizable rather than a bare user ID.
func (s *service) twoFactorAccountName(ctx context.Context, userID string) (string, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("auth: two-factor: %w", err)
	}
	primary, err := s.store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
	if err != nil {
		return "", fmt.Errorf("auth: two-factor: %w", err)
	}
	return primary.IMAPUsername, nil
}

// requireTwoFactorCode checks proof.Code against userID's active credential,
// under the same limit as the code at sign-in: otherwise a stolen session could
// simply guess six digits. A recovery code it accepts is used up.
func (s *service) requireTwoFactorCode(ctx context.Context, userID string, cred TwoFactorCredential, proof TwoFactorProof) error {
	if proof.Grant != "" {
		if _, err := s.requireGrant(proof.Grant, userID, ActionTwoFactorManage); err != nil {
			return err
		}
		s.verifications.use(proof.Grant)
		return nil
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: two-factor proof: %w", err)
	}
	subject := user.SignInSubject()
	attempt, wait, ok := s.twoFactorLimit.Acquire(addressKey(subject), ipKey(proof.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "two-factor", subject, wait)
	}
	if !s.verifyTOTPOrRecoveryCode(ctx, userID, cred, proof.Code) {
		return ErrInvalidCode
	}
	attempt.Release()
	s.twoFactorLimit.Reset(addressKey(subject))
	return nil
}

// requirePassword checks proof.Password against the mail server, the way
// signing in does and under the same limit.
func (s *service) requirePassword(ctx context.Context, userID string, proof TwoFactorProof) error {
	if proof.Grant != "" {
		if _, err := s.requireGrant(proof.Grant, userID, ActionTwoFactorOn); err != nil {
			return err
		}
		s.verifications.use(proof.Grant)
		return nil
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: two-factor proof: %w", err)
	}
	subject := user.SignInSubject()
	attempt, wait, ok := s.signInLimit.Acquire(addressKey(subject), ipKey(proof.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "sign-in", subject, wait)
	}
	err = s.checkPassword(ctx, subject, proof.Password)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return err // A failure: the attempt stays counted.
	case err == nil:
		s.signInLimit.Reset(addressKey(subject))
	}
	attempt.Release()
	return err
}

// checkPassword logs in to subject's mail server with password. Anything but
// the server being unavailable is ErrInvalidCredentials, as at sign-in.
func (s *service) checkPassword(ctx context.Context, subject, password string) error {
	target, err := s.signInTarget(ctx, subject)
	if err != nil {
		return fmt.Errorf("auth: two-factor proof: %w", err)
	}
	if s.identityHost(target.imap.host) {
		return s.checkPasswordAtIdentity(ctx, subject, target, password)
	}
	err = s.connectIMAP(ctx, target.sessionConfig(password, s.dial(target.imap.host)))
	if err == nil {
		return nil
	}
	var unavailable *imap.ErrUnavailable
	if errors.As(err, &unavailable) {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: two-factor proof refused: the mail server did not accept the password", "domain", domainOf(subject), "error", err)
	return ErrInvalidCredentials
}

// EnrollTwoFactor implements Service.EnrollTwoFactor:
// provisions a new pending TOTP secret (no row or Active -> Pending)
// without touching any existing Active credential's
// TOTPSecretEncrypted -- 2FA remains enforced at login (if it already was)
// until VerifyTwoFactor confirms the new secret.
func (s *service) EnrollTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) (TwoFactorEnrollment, error) {
	if err := ctx.Err(); err != nil {
		return TwoFactorEnrollment{}, err
	}
	if err := s.serverKeepsFactors(ctx, userID); err != nil {
		return TwoFactorEnrollment{}, err
	}

	existing, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: %w", err)
	}
	if ok && len(existing.TOTPSecretEncrypted) > 0 {
		err = s.requireTwoFactorCode(ctx, userID, existing, proof)
	} else {
		err = s.requirePassword(ctx, userID, proof)
	}
	if err != nil {
		return TwoFactorEnrollment{}, err
	}

	accountName, err := s.twoFactorAccountName(ctx, userID)
	if err != nil {
		return TwoFactorEnrollment{}, err
	}

	secret, provisioningURI, err := GenerateTOTPSecret(accountName)
	if err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: %w", err)
	}

	pendingSecretEncrypted, err := s.keys.Seal([]byte(secret), PendingTOTPSecretColumn.AD(userID))
	if err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: encrypt secret: %w", err)
	}

	if err := s.store.UpsertTwoFactorCredential(ctx, TwoFactorCredential{
		UserID:                 userID,
		TOTPSecretEncrypted:    existing.TOTPSecretEncrypted, // preserved until VerifyTwoFactor confirms the new one
		PendingSecretEncrypted: pendingSecretEncrypted,
	}); err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: %w", err)
	}

	return TwoFactorEnrollment{ProvisioningURI: provisioningURI}, nil
}

// VerifyTwoFactor implements Service.VerifyTwoFactor:
// confirms a pending enrollment with a real code, promoting Pending ->
// Active and returning the one-time-displayed recovery
// codes.
func (s *service) VerifyTwoFactor(ctx context.Context, userID string, code string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.serverKeepsFactors(ctx, userID); err != nil {
		return nil, err
	}

	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: %w", err)
	}
	if !ok || len(cred.PendingSecretEncrypted) == 0 {
		// No enrollment in progress -- nothing to confirm.
		return nil, ErrInvalidCode
	}

	pendingSecret, err := s.keys.Open(cred.PendingSecretEncrypted, PendingTOTPSecretColumn.AD(userID))
	if err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: decrypt pending secret: %w", err)
	}

	if !VerifyTOTPCode(string(pendingSecret), code) {
		return nil, ErrInvalidCode
	}

	plaintextCodes, hashes, err := GenerateRecoveryCodes()
	if err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: generate recovery codes: %w", err)
	}

	recoveryCodes := make([]RecoveryCode, len(hashes))
	for i, h := range hashes {
		recoveryCodes[i] = RecoveryCode{UserID: userID, CodeHash: h}
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, userID, recoveryCodes); err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: %w", err)
	}

	// Sealed again, not copied: the sealed value names its column.
	active, err := s.keys.Seal(pendingSecret, TOTPSecretColumn.AD(userID))
	if err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: encrypt secret: %w", err)
	}
	if err := s.store.UpsertTwoFactorCredential(ctx, TwoFactorCredential{
		UserID:                 userID,
		TOTPSecretEncrypted:    active,
		PendingSecretEncrypted: nil,
	}); err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: %w", err)
	}

	s.sendSecurityNotice(ctx, userID, securityNotice(s.noticeLanguage(ctx, userID), "twoFactorOn", nil))
	return plaintextCodes, nil
}

// DisableTwoFactor implements Service.DisableTwoFactor:
// removes the Two-Factor Credential (and its recovery codes) entirely
// (Active -> no row). Idempotent, like
// Logout -- disabling when 2FA isn't enabled simply succeeds.
func (s *service) DisableTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.serverKeepsFactors(ctx, userID); err != nil {
		return err
	}
	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: disable two-factor: %w", err)
	}
	if ok && len(cred.TOTPSecretEncrypted) > 0 {
		if err := s.requireTwoFactorCode(ctx, userID, cred, proof); err != nil {
			return err
		}
	}
	if err := s.clearTwoFactor(ctx, userID); err != nil {
		return err
	}
	if ok && len(cred.TOTPSecretEncrypted) > 0 {
		s.sendTwoFactorOffNotice(ctx, userID)
	}
	return nil
}

func (s *service) sendTwoFactorOffNotice(ctx context.Context, userID string) {
	s.sendSecurityNotice(ctx, userID, securityNotice(s.noticeLanguage(ctx, userID), "twoFactorOff", nil))
}

// clearTwoFactor removes userID's Two-Factor Credential and recovery codes.
func (s *service) clearTwoFactor(ctx context.Context, userID string) error {
	if err := s.store.DeleteTwoFactorCredential(ctx, userID); err != nil {
		return fmt.Errorf("auth: disable two-factor: %w", err)
	}
	return nil
}

// RegenerateRecoveryCodes implements Service.RegenerateRecoveryCodes:
// replaces userID's existing recovery codes with a fresh
// set, invalidating the old ones. Requires an Active Two-Factor
// Credential -- ErrTwoFactorNotEnabled otherwise.
func (s *service) RegenerateRecoveryCodes(ctx context.Context, userID string, proof TwoFactorProof) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.serverKeepsFactors(ctx, userID); err != nil {
		return nil, err
	}

	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: regenerate recovery codes: %w", err)
	}
	if !ok || len(cred.TOTPSecretEncrypted) == 0 {
		return nil, ErrTwoFactorNotEnabled
	}
	if err := s.requireTwoFactorCode(ctx, userID, cred, proof); err != nil {
		return nil, err
	}

	plaintextCodes, hashes, err := GenerateRecoveryCodes()
	if err != nil {
		return nil, fmt.Errorf("auth: regenerate recovery codes: %w", err)
	}

	recoveryCodes := make([]RecoveryCode, len(hashes))
	for i, h := range hashes {
		recoveryCodes[i] = RecoveryCode{UserID: userID, CodeHash: h}
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, userID, recoveryCodes); err != nil {
		return nil, fmt.Errorf("auth: regenerate recovery codes: %w", err)
	}

	s.sendSecurityNotice(ctx, userID, securityNotice(s.noticeLanguage(ctx, userID), "recoveryCodesCreated", nil))
	return plaintextCodes, nil
}
