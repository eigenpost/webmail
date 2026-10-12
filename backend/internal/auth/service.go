package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// LoginRequest carries the mailbox connection details submitted at login
// time (research.md §6 -- always includes host/port/TLS mode alongside
// username/password, since a brand-new mailbox has no stored record to
// look connection settings up from).
type LoginRequest struct {
	IMAPHost     string
	IMAPPort     int
	IMAPTLSMode  imap.TLSMode
	IMAPUsername string
	IMAPSecret   string // never logged
}

// LoginResult is returned by a successful (non-2FA-pending) Login, and by
// CompleteTwoFactorLogin. AccessToken/AccessTokenExpiresAt are this
// package's short-lived, stateless, self-verifying bearer token (see
// access_token.go) -- the two-tier auth design's second tier, minted
// alongside the session cookie on every successful login so the caller
// never needs a separate round trip to get one.
type LoginResult struct {
	Session              Session
	AccessToken          string
	AccessTokenExpiresAt time.Time
}

// AccountSummary is the caller-facing view of a Mail Account -- never
// includes any Secret field (contracts/auth-engine.go.md's behavioral
// contract).
type AccountSummary struct {
	ID               string
	IMAPUsername     string
	IsPrimary        bool
	CredentialStatus string // "ok" | "needs_update"
}

// IMAPConnectionConfig mirrors imap.SessionConfig's connection-detail
// fields (host/port/TLS/username/secret), reused here to avoid a second,
// slightly-different shape for the same concept.
type IMAPConnectionConfig struct {
	Host     string
	Port     int
	TLSMode  imap.TLSMode
	Username string
	Secret   string // never logged
}

// SMTPConnectionConfig mirrors smtp.SMTPConfig's connection-detail fields.
type SMTPConnectionConfig struct {
	Host     string
	Port     int
	TLSMode  imap.TLSMode
	Username string
	Secret   string // never logged
}

// SieveConnectionConfig mirrors sieve.SieveConfig's connection-detail
// fields.
type SieveConnectionConfig struct {
	Host     string
	Port     int
	TLSMode  imap.TLSMode
	Username string
	Secret   string // never logged
}

// AccountConfig bundles the (IMAP required, SMTP/Sieve optional) connection
// settings for one Mail Account (contracts/auth-engine.go.md).
type AccountConfig struct {
	IMAP  IMAPConnectionConfig
	SMTP  *SMTPConnectionConfig  // nil if not configured for this account
	Sieve *SieveConnectionConfig // nil if not configured for this account
}

// TwoFactorEnrollment is returned by EnrollTwoFactor.
type TwoFactorEnrollment struct {
	ProvisioningURI string // otpauth:// URI for QR-code rendering
}

// Service is the account-management capability internal/api consumes
// (contracts/auth-engine.go.md). All methods respect ctx cancellation
// (Constitution Principle I). Method bodies are filled in per user story
// (tasks.md Phase 3+); this file defines the full interface shape and a
// constructible, compiling skeleton so Phase 3+ implementation work has a
// stable contract to code against.
type Service interface {
	// Login validates req's IMAP credentials live against the mail server
	// (research.md §6, reusing internal/imap.Session.Connect -- no
	// parallel credential-checking path). If no existing User's primary
	// Mail Account matches (IMAPHost, IMAPUsername), a new User + primary
	// Mail Account is created atomically (FR-002). If the matched/created
	// User has an active Two-Factor Credential, Login returns
	// ErrTwoFactorRequired with a PendingLoginToken instead of a Session --
	// the caller must then call CompleteTwoFactorLogin. Returns
	// ErrInvalidCredentials (FR-015, generic across "bad username" and
	// "bad password") on any live-connect failure that isn't itself an
	// infrastructure problem (ErrUnavailable propagates as-is).
	Login(ctx context.Context, req LoginRequest) (LoginResult, error)

	// CompleteTwoFactorLogin finishes a login that returned
	// ErrTwoFactorRequired, given the PendingLoginToken and a TOTP code (or
	// an unused recovery code). Returns a LoginResult (Session + a freshly
	// minted access token) on success, exactly like Login's own successful
	// return shape.
	CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string) (LoginResult, error)

	// Logout deletes the Session identified by token, if any (idempotent).
	Logout(ctx context.Context, token string) error

	// CurrentUser resolves token to the authenticated User, or
	// ErrUnauthenticated if token doesn't map to a live Session.
	CurrentUser(ctx context.Context, token string) (User, error)

	// ListAccounts returns every Mail Account owned by userID (research.md
	// §7 -- scoped by owner at the query level, not filtered after fetch).
	ListAccounts(ctx context.Context, userID string) ([]AccountSummary, error)

	// AddAccount validates cfg live (FR-016, same pre-flight-check pattern
	// as internal/smtp.OutgoingMessage.validate) before creating a new,
	// non-primary Mail Account owned by userID.
	AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error)

	// RemoveAccount deletes a non-primary Mail Account owned by userID.
	// Returns ErrPrimaryAccountImmutable if accountID is that User's
	// primary account (FR-008) -- there is no force/override parameter;
	// this rejection is unconditional.
	RemoveAccount(ctx context.Context, userID string, accountID string) error

	// UpdateCredentials re-validates cfg live (FR-016) before replacing the
	// stored, encrypted connection secret(s) for accountID (primary or
	// additional -- FR-010), and resets CredentialStatus to "ok" on
	// success.
	UpdateCredentials(ctx context.Context, userID string, accountID string, cfg AccountConfig) error

	// EnrollTwoFactor provisions a new pending TOTP secret for userID
	// (data-model.md "Two-Factor Credential" Pending state) and returns a
	// provisioning URI (for QR-code rendering) -- 2FA is not yet enforced
	// at login until VerifyTwoFactor succeeds.
	EnrollTwoFactor(ctx context.Context, userID string) (TwoFactorEnrollment, error)

	// VerifyTwoFactor confirms a pending enrollment with a real code from
	// the authenticator app, promoting it to active (data-model.md's
	// Pending -> Active transition) and returning the one-time-displayed
	// set of recovery codes.
	VerifyTwoFactor(ctx context.Context, userID string, code string) (recoveryCodes []string, err error)

	// DisableTwoFactor removes userID's own Two-Factor Credential entirely
	// (FR-013).
	DisableTwoFactor(ctx context.Context, userID string) error

	// RegenerateRecoveryCodes replaces userID's existing recovery codes
	// with a fresh set, invalidating the old ones (FR-013).
	RegenerateRecoveryCodes(ctx context.Context, userID string) (recoveryCodes []string, err error)

	// AdminDisableTwoFactor is an administrator-only recovery action
	// (FR-018): adminUserID disables targetUserID's two-factor
	// authentication. Returns ErrNotAdministrator if adminUserID doesn't
	// have the administrator role (FR-019). Records a Recovery Action
	// Record (FR-020) on success.
	AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error

	// ListRecoveryActions returns the audit trail (FR-020), restricted to
	// administrators (ErrNotAdministrator otherwise).
	ListRecoveryActions(ctx context.Context, adminUserID string) ([]RecoveryActionRecord, error)

	// MintAccessToken mints a fresh, short-lived (AccessTokenTTL) bearer
	// access token embedding user's identity/administrator role -- the
	// two-tier auth design's second tier (access_token.go). Called by Login/
	// CompleteTwoFactorLogin on every successful login, and by
	// GET /api/v1/auth/session on every call (its "silent refresh" dual
	// role, contracts/auth-api.md). Does no I/O, but still respects ctx
	// cancellation like every other Service method, for interface
	// consistency (Constitution Principle I).
	MintAccessToken(ctx context.Context, user User) (token string, expiresAt time.Time, err error)
}

// imapConnectFunc abstracts internal/imap.Session.Connect for test
// injection (research.md §6, tasks.md T014): Login/AddAccount/
// UpdateCredentials MUST go through this seam rather than a second,
// hand-rolled credential-checking path, but unit tests should not need a
// real IMAP server to exercise the branching logic around it.
type imapConnectFunc func(ctx context.Context, cfg imap.SessionConfig) error

// defaultIMAPConnect is the production imapConnectFunc: a one-shot
// connect-and-login-then-close, exactly research.md §6's "reuses
// internal/imap's existing Session.Connect ... then closing the session"
// description. It never keeps the connection open -- Login only needs to
// know whether the credentials are valid, not to serve subsequent IMAP
// traffic (that is cmd/server/main.go's per-request resolver's job,
// tasks.md T022).
func defaultIMAPConnect(ctx context.Context, cfg imap.SessionConfig) error {
	sess := &imap.Session{}
	if err := sess.Connect(ctx, cfg); err != nil {
		return err
	}
	return sess.Close(ctx)
}

// smtpConnectFunc/sieveConnectFunc are AddAccount/UpdateCredentials's SMTP/
// Sieve-side counterparts to imapConnectFunc -- same test-injection
// rationale (research.md §6), same "no parallel credential-checking path"
// rule: both go through internal/smtp/internal/sieve's own existing
// Capabilities call (a connect-authenticate-then-close round trip with no
// side effects), never a hand-rolled connectivity check.
type smtpConnectFunc func(ctx context.Context, cfg smtp.SMTPConfig) error
type sieveConnectFunc func(ctx context.Context, cfg sieve.SieveConfig) error

func defaultSMTPConnect(ctx context.Context, cfg smtp.SMTPConfig) error {
	client := &smtp.Client{}
	_, err := client.Capabilities(ctx, cfg)
	return err
}

func defaultSieveConnect(ctx context.Context, cfg sieve.SieveConfig) error {
	client := &sieve.Client{}
	_, err := client.Capabilities(ctx, cfg)
	return err
}

// pendingLogin is the ephemeral, in-memory record backing a
// PendingLoginToken (contracts/auth-engine.go.md's ErrTwoFactorRequired):
// data-model.md defines no persisted entity for this -- it is a short-lived
// intermediate step between Login and CompleteTwoFactorLogin, not a Session
// and not something any other Store consumer needs to see, so it is kept
// in-process rather than added to the schema. This means a pending
// two-factor login does not survive a process restart -- an acceptable
// tradeoff given its intentionally short lifetime (pendingLoginTTL) and
// this project's existing single-process deployment model (mirroring how
// internal/imap's Session state is also single-process, not distributed).
type pendingLogin struct {
	userID    string
	expiresAt time.Time
}

// pendingLoginTTL bounds how long a PendingLoginToken remains usable before
// CompleteTwoFactorLogin (tasks.md T038) must reject it as expired.
const pendingLoginTTL = 5 * time.Minute

// service is the concrete Service implementation.
type service struct {
	store     Store
	encryptor *Encryptor

	// sessionDuration is how long a newly-issued Session remains valid
	// (data-model.md leaves the concrete duration to tasks.md).
	sessionDuration time.Duration

	// now is a seam for tests; production callers get the real clock.
	now func() time.Time

	// connectIMAP/connectSMTP/connectSieve are seams for tests (research.md
	// §6); production callers get defaultIMAPConnect/defaultSMTPConnect/
	// defaultSieveConnect.
	connectIMAP  imapConnectFunc
	connectSMTP  smtpConnectFunc
	connectSieve sieveConnectFunc

	// pendingMu/pending back Login's two-factor-required branch and
	// CompleteTwoFactorLogin's (tasks.md T038) consumption of it. See
	// pendingLogin's doc comment for why this is in-memory, not persisted.
	pendingMu sync.Mutex
	pending   map[string]pendingLogin

	// closer, if set, closes kept-open mail-server connections when
	// credentials change, an account is removed or a user logs out
	// (specs/010 FR-008). nil means there is nothing to close.
	closer ConnectionCloser
}

// ConnectionCloser closes kept-open mail-server connections (the IMAP pool,
// specs/010) for one account or for every account of one user. Both must
// finish before returning, so the user's action completes only once the
// old connections are gone.
type ConnectionCloser interface {
	CloseAccount(ctx context.Context, accountID string) error
	CloseUser(ctx context.Context, userID string) error
}

// ServiceOption configures NewService.
type ServiceOption func(*service)

// WithConnectionCloser makes the Service close kept-open connections on
// UpdateCredentials, RemoveAccount and Logout. A nil closer is ignored.
func WithConnectionCloser(c ConnectionCloser) ServiceOption {
	return func(s *service) { s.closer = c }
}

// NewService constructs a Service backed by store, encrypting/decrypting
// stored secrets with encryptor.
func NewService(store Store, encryptor *Encryptor, opts ...ServiceOption) Service {
	s := &service{
		store:           store,
		encryptor:       encryptor,
		sessionDuration: DefaultSessionDuration,
		now:             time.Now,
		connectIMAP:     defaultIMAPConnect,
		connectSMTP:     defaultSMTPConnect,
		connectSieve:    defaultSieveConnect,
		pending:         make(map[string]pendingLogin),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Login implements Service.Login (tasks.md T017). See research.md §6 for
// the (IMAPHost, IMAPUsername) lookup-key rationale and the "ignore
// resubmitted host/port/TLS values" re-validation rule.
func (s *service) Login(ctx context.Context, req LoginRequest) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	existingUser, lookupErr := s.store.FindUserByPrimaryIMAP(ctx, req.IMAPHost, req.IMAPUsername)
	found := lookupErr == nil

	var connectCfg imap.SessionConfig
	var primary MailAccount

	if found {
		var err error
		primary, err = s.store.GetMailAccount(ctx, existingUser.ID, existingUser.PrimaryAccountID)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: login: %w", err)
		}
		// Re-validate against the STORED connection settings -- only the
		// submitted password is used, per research.md §6 -- so a login
		// request can't silently redirect an existing account's live check
		// to a different host/port/TLS mode than the one already on file.
		connectCfg = imap.SessionConfig{
			AccountID: primary.ID,
			Host:      primary.IMAPHost,
			Port:      primary.IMAPPort,
			TLSMode:   primary.IMAPTLSMode,
			Username:  primary.IMAPUsername,
			Secret:    req.IMAPSecret,
		}
	} else {
		connectCfg = imap.SessionConfig{
			Host:     req.IMAPHost,
			Port:     req.IMAPPort,
			TLSMode:  req.IMAPTLSMode,
			Username: req.IMAPUsername,
			Secret:   req.IMAPSecret,
		}
	}

	if err := s.connectIMAP(ctx, connectCfg); err != nil {
		var unavailable *imap.ErrUnavailable
		if errors.As(err, &unavailable) {
			// Infrastructure problem, not a credentials problem --
			// propagate as-is (contracts/auth-engine.go.md).
			return LoginResult{}, err
		}
		// Everything else (ErrReauthRequired, a dial-succeeded-but-login-
		// rejected failure, or any other connect failure) is FR-015's
		// deliberately generic "invalid credentials".
		return LoginResult{}, ErrInvalidCredentials
	}

	user := existingUser
	if !found {
		secretEncrypted, err := s.encryptor.Encrypt([]byte(req.IMAPSecret))
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: login: encrypt secret: %w", err)
		}
		newUser, _, err := s.store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost:            req.IMAPHost,
			IMAPPort:            req.IMAPPort,
			IMAPTLSMode:         req.IMAPTLSMode,
			IMAPUsername:        req.IMAPUsername,
			IMAPSecretEncrypted: secretEncrypted,
			CredentialStatus:    CredentialStatusOK,
		})
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: login: create user: %w", err)
		}
		user = newUser
	}

	cred, hasCred, err := s.store.GetTwoFactorCredential(ctx, user.ID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: %w", err)
	}
	if hasCred && len(cred.TOTPSecretEncrypted) > 0 {
		token, err := s.beginPendingLogin(user.ID)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: login: %w", err)
		}
		return LoginResult{}, &ErrTwoFactorRequired{PendingLoginToken: token}
	}

	session, err := s.issueSession(ctx, user.ID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: issue session: %w", err)
	}

	accessToken, accessTokenExpiresAt, err := s.mintAccessToken(user)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: mint access token: %w", err)
	}

	return LoginResult{
		Session:              session,
		AccessToken:          accessToken,
		AccessTokenExpiresAt: accessTokenExpiresAt,
	}, nil
}

// mintAccessToken is the shared, unexported implementation both
// Service.MintAccessToken and Login/CompleteTwoFactorLogin's own
// access-token-minting step go through -- no parallel embed-and-sign logic.
func (s *service) mintAccessToken(user User) (token string, expiresAt time.Time, err error) {
	expiresAt = s.now().Add(AccessTokenTTL)
	claims := AccessTokenClaims{
		UserID:          user.ID,
		IsAdministrator: user.IsAdministrator,
		ExpiresAt:       expiresAt,
	}
	token, err = s.encryptor.MintAccessToken(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// MintAccessToken implements Service.MintAccessToken.
func (s *service) MintAccessToken(ctx context.Context, user User) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	return s.mintAccessToken(user)
}

// beginPendingLogin records a new pending two-factor login for userID and
// returns its opaque token (contracts/auth-engine.go.md's
// ErrTwoFactorRequired.PendingLoginToken).
func (s *service) beginPendingLogin(userID string) (string, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return "", err
	}

	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]pendingLogin)
	}
	s.pending[token] = pendingLogin{userID: userID, expiresAt: s.now().Add(pendingLoginTTL)}
	return token, nil
}

// issueSession generates a fresh Session token and persists it, per
// research.md §4.
func (s *service) issueSession(ctx context.Context, userID string) (Session, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return Session{}, err
	}

	now := s.now()
	session := Session{
		Token:     token,
		UserID:    userID,
		CreatedAt: now,
		ExpiresAt: now.Add(s.sessionDuration),
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return Session{}, err
	}
	return session, nil
}

// CompleteTwoFactorLogin implements Service.CompleteTwoFactorLogin (tasks.md
// T038): validates pendingLoginToken against the same in-memory
// pendingLogin map Login's ErrTwoFactorRequired branch populates
// (beginPendingLogin) -- no second, parallel pending-login mechanism -- then
// validates code as either a current TOTP code or an unused recovery code,
// and, on success, issues a Session exactly like Login's own
// session-issuance path (issueSession).
func (s *service) CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	userID, ok := s.lookupPendingLogin(pendingLoginToken)
	if !ok {
		return LoginResult{}, ErrInvalidCredentials
	}

	cred, hasCred, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil || !hasCred || len(cred.TOTPSecretEncrypted) == 0 {
		// The pending login was for a User whose Two-Factor Credential has
		// since been removed (e.g. an administrator's recovery action) --
		// no code can complete it.
		return LoginResult{}, ErrInvalidCredentials
	}

	if s.verifyTOTPOrRecoveryCode(ctx, userID, cred, code) {
		s.consumePendingLogin(pendingLoginToken)
		session, err := s.issueSession(ctx, userID)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: complete two-factor login: issue session: %w", err)
		}

		user, err := s.store.GetUserByID(ctx, userID)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: complete two-factor login: %w", err)
		}
		accessToken, accessTokenExpiresAt, err := s.mintAccessToken(user)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: complete two-factor login: mint access token: %w", err)
		}

		return LoginResult{
			Session:              session,
			AccessToken:          accessToken,
			AccessTokenExpiresAt: accessTokenExpiresAt,
		}, nil
	}

	return LoginResult{}, ErrInvalidCredentials
}

// lookupPendingLogin returns the userID a still-valid (unexpired)
// pendingLoginToken was issued for, without consuming it -- an incorrect
// code should not invalidate the token, letting the caller retry within
// pendingLoginTTL.
func (s *service) lookupPendingLogin(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()

	entry, ok := s.pending[token]
	if !ok {
		return "", false
	}
	if !entry.expiresAt.After(s.now()) {
		delete(s.pending, token)
		return "", false
	}
	return entry.userID, true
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
// (which it consumes on match -- single-use per data-model.md).
func (s *service) verifyTOTPOrRecoveryCode(ctx context.Context, userID string, cred TwoFactorCredential, code string) bool {
	secret, err := s.encryptor.Decrypt(cred.TOTPSecretEncrypted)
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

// Logout implements Service.Logout (tasks.md T018): idempotent, per
// contracts/auth-engine.go.md.
func (s *service) Logout(ctx context.Context, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if token == "" {
		return nil
	}
	// Resolve the user before the session is gone, to close their
	// connections after.
	var userID string
	if s.closer != nil {
		if sess, err := s.store.GetSession(ctx, token); err == nil {
			userID = sess.UserID
		}
	}
	if err := s.store.DeleteSession(ctx, token); err != nil {
		return err
	}
	if userID != "" {
		s.closeConnections(ctx, "logout", func() error { return s.closer.CloseUser(ctx, userID) })
	}
	return nil
}

// closeConnections runs a ConnectionCloser call. A failure is logged but
// never fails the user's action, which has already succeeded.
func (s *service) closeConnections(ctx context.Context, action string, close func() error) {
	if err := close(); err != nil {
		slog.Default().WarnContext(ctx, "auth: closing kept-open mail connections failed", "action", action, "error", err)
	}
}

// CurrentUser implements Service.CurrentUser (tasks.md T018): missing and
// expired Sessions are treated identically (data-model.md "Session"
// validation rules) -- both simply ErrUnauthenticated.
func (s *service) CurrentUser(ctx context.Context, token string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	if token == "" {
		return User{}, ErrUnauthenticated
	}

	session, err := s.store.GetSession(ctx, token)
	if err != nil {
		return User{}, ErrUnauthenticated
	}
	if !session.ExpiresAt.After(s.now()) {
		return User{}, ErrUnauthenticated
	}

	user, err := s.store.GetUserByID(ctx, session.UserID)
	if err != nil {
		return User{}, ErrUnauthenticated
	}

	if cred, ok, err := s.store.GetTwoFactorCredential(ctx, user.ID); err == nil && ok && len(cred.TOTPSecretEncrypted) > 0 {
		user.TwoFactorEnabled = true
	}

	return user, nil
}

// toAccountSummary maps a Store-level MailAccount to the caller-facing
// AccountSummary -- never carries a Secret field (contracts/auth-engine.go.md's
// behavioral contract).
func toAccountSummary(a MailAccount) AccountSummary {
	return AccountSummary{
		ID:               a.ID,
		IMAPUsername:     a.IMAPUsername,
		IsPrimary:        a.IsPrimary,
		CredentialStatus: a.CredentialStatus,
	}
}

// ListAccounts implements Service.ListAccounts (tasks.md T025): scoped to
// userID at the Store query level (research.md §7).
func (s *service) ListAccounts(ctx context.Context, userID string) ([]AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	accounts, err := s.store.ListMailAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: list accounts: %w", err)
	}

	out := make([]AccountSummary, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, toAccountSummary(a))
	}
	return out, nil
}

// AddAccount implements Service.AddAccount (tasks.md T025): live-validates
// every configured protocol (IMAP required, SMTP/Sieve optional -- FR-016)
// via the same imapConnectFunc/smtpConnectFunc/sieveConnectFunc seams
// Login/research.md §6 established, wrapping any live-check failure in
// ErrInvalidAccount before ever writing to Store -- no partial/invalid row
// is ever persisted.
func (s *service) AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}

	imapCfg := imap.SessionConfig{
		Host:     cfg.IMAP.Host,
		Port:     cfg.IMAP.Port,
		TLSMode:  cfg.IMAP.TLSMode,
		Username: cfg.IMAP.Username,
		Secret:   cfg.IMAP.Secret,
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return AccountSummary{}, &ErrInvalidAccount{Err: err}
	}

	account := MailAccount{
		OwnerUserID:      userID,
		IMAPHost:         cfg.IMAP.Host,
		IMAPPort:         cfg.IMAP.Port,
		IMAPTLSMode:      cfg.IMAP.TLSMode,
		IMAPUsername:     cfg.IMAP.Username,
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.IMAP.Secret))
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: encrypt imap secret: %w", err)
	}
	account.IMAPSecretEncrypted = imapSecretEncrypted

	if cfg.SMTP != nil {
		smtpCfg := smtp.SMTPConfig{
			Host:     cfg.SMTP.Host,
			Port:     cfg.SMTP.Port,
			TLSMode:  cfg.SMTP.TLSMode,
			Username: cfg.SMTP.Username,
			Secret:   cfg.SMTP.Secret,
		}
		if err := s.connectSMTP(ctx, smtpCfg); err != nil {
			return AccountSummary{}, &ErrInvalidAccount{Err: err}
		}

		smtpSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.SMTP.Secret))
		if err != nil {
			return AccountSummary{}, fmt.Errorf("auth: add account: encrypt smtp secret: %w", err)
		}

		host, username, tlsMode, port := cfg.SMTP.Host, cfg.SMTP.Username, cfg.SMTP.TLSMode, cfg.SMTP.Port
		account.SMTPHost = &host
		account.SMTPUsername = &username
		account.SMTPTLSMode = &tlsMode
		account.SMTPPort = &port
		account.SMTPSecretEncrypted = smtpSecretEncrypted
	}

	if cfg.Sieve != nil {
		sieveCfg := sieve.SieveConfig{
			Host:     cfg.Sieve.Host,
			Port:     cfg.Sieve.Port,
			TLSMode:  cfg.Sieve.TLSMode,
			Username: cfg.Sieve.Username,
			Secret:   cfg.Sieve.Secret,
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return AccountSummary{}, &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.Sieve.Secret))
		if err != nil {
			return AccountSummary{}, fmt.Errorf("auth: add account: encrypt sieve secret: %w", err)
		}

		host, username, tlsMode, port := cfg.Sieve.Host, cfg.Sieve.Username, cfg.Sieve.TLSMode, cfg.Sieve.Port
		account.SieveHost = &host
		account.SieveUsername = &username
		account.SieveTLSMode = &tlsMode
		account.SievePort = &port
		account.SieveSecretEncrypted = sieveSecretEncrypted
	}

	created, err := s.store.InsertMailAccount(ctx, account)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}

	return toAccountSummary(created), nil
}

// RemoveAccount implements Service.RemoveAccount (tasks.md T025): the
// primary-account immutability check is unconditional -- no force/override
// parameter exists anywhere on this interface (FR-008).
func (s *service) RemoveAccount(ctx context.Context, userID string, accountID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: remove account: %w", err)
	}
	if account.IsPrimary {
		return ErrPrimaryAccountImmutable
	}

	if err := s.store.DeleteMailAccount(ctx, userID, accountID); err != nil {
		return fmt.Errorf("auth: remove account: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "remove account", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
	return nil
}

// UpdateCredentials implements Service.UpdateCredentials (tasks.md T030):
// re-validates the supplied secret(s) live via the same imapConnectFunc/
// smtpConnectFunc/sieveConnectFunc seams AddAccount uses (FR-016, no
// parallel credential-checking path) before ever touching Store, so a
// still-incorrect update leaves the existing stored secret(s)/
// CredentialStatus untouched (no partial write).
//
// Only the secrets are updated (contracts/auth-api.md, "Updates the stored
// connection secret(s)"), so each check dials the STORED host, port, TLS
// mode and username of that protocol; the host/port/username in the
// request are ignored (review finding B10: otherwise a request pointing at
// a server that accepts any password would store a junk secret). Only the
// protocols present in cfg are checked and written: an omitted SMTP or
// Sieve block keeps its stored secret (the frontend sends null when a
// toggle is off). A secret for a protocol the account has no stored host
// for is rejected as invalid, since there is nothing to check it against.
func (s *service) UpdateCredentials(ctx context.Context, userID string, accountID string, cfg AccountConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	stored, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: update credentials: %w", err)
	}

	imapCfg := imap.SessionConfig{
		AccountID: accountID,
		Host:      stored.IMAPHost,
		Port:      stored.IMAPPort,
		TLSMode:   stored.IMAPTLSMode,
		Username:  stored.IMAPUsername,
		Secret:    cfg.IMAP.Secret,
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return &ErrInvalidAccount{Err: err}
	}

	// Nil SMTP/Sieve secrets tell Store.UpdateMailAccountCredentials to
	// keep the stored ones.
	account := MailAccount{
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.IMAP.Secret))
	if err != nil {
		return fmt.Errorf("auth: update credentials: encrypt imap secret: %w", err)
	}
	account.IMAPSecretEncrypted = imapSecretEncrypted

	if cfg.SMTP != nil {
		if stored.SMTPHost == nil || stored.SMTPPort == nil || stored.SMTPTLSMode == nil || stored.SMTPUsername == nil {
			return &ErrInvalidAccount{Err: errors.New("account has no SMTP configuration to update")}
		}
		smtpCfg := smtp.SMTPConfig{
			Host:     *stored.SMTPHost,
			Port:     *stored.SMTPPort,
			TLSMode:  *stored.SMTPTLSMode,
			Username: *stored.SMTPUsername,
			Secret:   cfg.SMTP.Secret,
		}
		if err := s.connectSMTP(ctx, smtpCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		smtpSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.SMTP.Secret))
		if err != nil {
			return fmt.Errorf("auth: update credentials: encrypt smtp secret: %w", err)
		}
		account.SMTPSecretEncrypted = smtpSecretEncrypted
	}

	if cfg.Sieve != nil {
		if stored.SieveHost == nil || stored.SievePort == nil || stored.SieveTLSMode == nil || stored.SieveUsername == nil {
			return &ErrInvalidAccount{Err: errors.New("account has no Sieve configuration to update")}
		}
		sieveCfg := sieve.SieveConfig{
			Host:     *stored.SieveHost,
			Port:     *stored.SievePort,
			TLSMode:  *stored.SieveTLSMode,
			Username: *stored.SieveUsername,
			Secret:   cfg.Sieve.Secret,
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.encryptor.Encrypt([]byte(cfg.Sieve.Secret))
		if err != nil {
			return fmt.Errorf("auth: update credentials: encrypt sieve secret: %w", err)
		}
		account.SieveSecretEncrypted = sieveSecretEncrypted
	}

	if err := s.store.UpdateMailAccountCredentials(ctx, userID, accountID, account); err != nil {
		return fmt.Errorf("auth: update credentials: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "update credentials", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
	return nil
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

// EnrollTwoFactor implements Service.EnrollTwoFactor (tasks.md T036):
// provisions a new pending TOTP secret (data-model.md's (no row)/Active ->
// Pending transition) without touching any existing Active credential's
// TOTPSecretEncrypted -- 2FA remains enforced at login (if it already was)
// until VerifyTwoFactor confirms the new secret.
func (s *service) EnrollTwoFactor(ctx context.Context, userID string) (TwoFactorEnrollment, error) {
	if err := ctx.Err(); err != nil {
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

	pendingSecretEncrypted, err := s.encryptor.Encrypt([]byte(secret))
	if err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: encrypt secret: %w", err)
	}

	existing, _, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return TwoFactorEnrollment{}, fmt.Errorf("auth: enroll two-factor: %w", err)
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

// VerifyTwoFactor implements Service.VerifyTwoFactor (tasks.md T036):
// confirms a pending enrollment with a real code, promoting Pending ->
// Active (data-model.md) and returning the one-time-displayed recovery
// codes.
func (s *service) VerifyTwoFactor(ctx context.Context, userID string, code string) ([]string, error) {
	if err := ctx.Err(); err != nil {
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

	pendingSecret, err := s.encryptor.Decrypt(cred.PendingSecretEncrypted)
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

	if err := s.store.UpsertTwoFactorCredential(ctx, TwoFactorCredential{
		UserID:                 userID,
		TOTPSecretEncrypted:    cred.PendingSecretEncrypted,
		PendingSecretEncrypted: nil,
	}); err != nil {
		return nil, fmt.Errorf("auth: verify two-factor: %w", err)
	}

	return plaintextCodes, nil
}

// DisableTwoFactor implements Service.DisableTwoFactor (tasks.md T037):
// removes the Two-Factor Credential (and its recovery codes) entirely
// (FR-013, data-model.md's Active -> (no row) transition). Idempotent, like
// Logout -- disabling when 2FA isn't enabled simply succeeds.
func (s *service) DisableTwoFactor(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.DeleteTwoFactorCredential(ctx, userID); err != nil {
		return fmt.Errorf("auth: disable two-factor: %w", err)
	}
	return nil
}

// RegenerateRecoveryCodes implements Service.RegenerateRecoveryCodes
// (tasks.md T037): replaces userID's existing recovery codes with a fresh
// set (FR-013), invalidating the old ones. Requires an Active Two-Factor
// Credential -- ErrTwoFactorNotEnabled otherwise.
func (s *service) RegenerateRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: regenerate recovery codes: %w", err)
	}
	if !ok || len(cred.TOTPSecretEncrypted) == 0 {
		return nil, ErrTwoFactorNotEnabled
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

	return plaintextCodes, nil
}

// requireAdministrator resolves adminUserID and confirms it currently has
// the administrator role, per data-model.md's Recovery Action Record
// validation rule ("AdministratorUserID MUST reference a User with
// IsAdministrator = true at the time of the action, enforced in the service
// layer, not just the schema") -- re-verified here rather than trusted from
// the caller (contracts/auth-engine.go.md, FR-019). Any lookup failure is
// treated the same as "not an administrator", since a caller this package
// cannot resolve to a real, currently-privileged User has no business
// performing an administrator-only action.
func (s *service) requireAdministrator(ctx context.Context, adminUserID string) (User, error) {
	admin, err := s.store.GetUserByID(ctx, adminUserID)
	if err != nil || !admin.IsAdministrator {
		return User{}, ErrNotAdministrator
	}
	return admin, nil
}

// AdminDisableTwoFactor implements Service.AdminDisableTwoFactor (tasks.md
// T043, FR-018-FR-020): re-verifies adminUserID's administrator role
// (requireAdministrator) before doing anything else, then reuses
// DisableTwoFactor's own "clear the Two-Factor Credential" logic for
// targetUserID rather than duplicating it (no parallel credential-clearing
// path). On success, also invalidates every Session currently held by
// targetUserID (data-model.md's Session entity note / research.md §4's
// rationale -- a recovery action should invalidate sessions that might have
// been established under compromised circumstances) and records a Recovery
// Action Record (FR-020) as the last step, so the audit trail is only ever
// written once the action has actually taken effect.
func (s *service) AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return err
	}

	if _, err := s.store.GetUserByID(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: target user: %w", err)
	}

	if err := s.DisableTwoFactor(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: %w", err)
	}

	if err := s.store.DeleteSessionsForUser(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: invalidate sessions: %w", err)
	}

	if _, err := s.store.InsertRecoveryActionRecord(ctx, RecoveryActionRecord{
		AdministratorUserID: adminUserID,
		AffectedUserID:      targetUserID,
		Action:              RecoveryActionDisableTwoFactor,
	}); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: record recovery action: %w", err)
	}

	return nil
}

// ListRecoveryActions implements Service.ListRecoveryActions (tasks.md
// T043, FR-020): restricted to administrators (requireAdministrator), same
// re-verification rule as AdminDisableTwoFactor.
func (s *service) ListRecoveryActions(ctx context.Context, adminUserID string) ([]RecoveryActionRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return nil, err
	}

	records, err := s.store.ListRecoveryActionRecords(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: list recovery actions: %w", err)
	}
	return records, nil
}
