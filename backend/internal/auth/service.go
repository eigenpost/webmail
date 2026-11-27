package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/discovery"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/secrets"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// LoginRequest is what a person signs in with: an address and a
// password. The mail servers come from the operator configuration or
// discovery, never from the request.
type LoginRequest struct {
	Email    string
	Password string // never logged
	// ClientIP is who is signing in, for the failure limits (specs/016
	// R6). The zero value counts against the address only.
	ClientIP netip.Addr
	// Host is the address the request came to, such as mail.example.org, for
	// domains that sign in only at their own. Empty when not from a browser.
	Host string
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
	NewSignatureID   *string
	ReplySignatureID *string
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
// settings for one Mail Account.
type AccountConfig struct {
	IMAP  IMAPConnectionConfig
	SMTP  *SMTPConnectionConfig  // nil if not configured for this account
	Sieve *SieveConnectionConfig // nil if not configured for this account
}

// TwoFactorProof is what changing a person's own two-factor setting must show
// beyond the session, so a stolen session can't remove or replace the second
// factor: a current authenticator or recovery code while two-factor is on, the
// mail password to turn it on. Failures count against the same limits as signing in.
type TwoFactorProof struct {
	Password string // never logged
	Code     string
	// Grant is a verification already passed in the modal; with one, Password
	// and Code aren't looked at.
	Grant    string // never logged
	ClientIP netip.Addr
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
	// Login signs a person in by address and password (specs/016,
	// data-model.md "Sign-in order"): the address is normalised (an invalid
	// one is ErrInvalidCredentials, with no lookup and no connection); the
	// User is found by sign-in address, else the servers are resolved and
	// the User found by (IMAP host, IMAP username) and the address
	// recorded, else a new User + primary Mail Account (IMAP and SMTP from
	// the resolver, one password for both) is created. A `servers` entry
	// for the domain overrides an existing primary account's stored
	// settings (research R4), and a primary account without SMTP gets the
	// configured one; both are stored once the password checks out.
	// The password is checked live against the IMAP server. If the User has
	// an active Two-Factor Credential, Login returns ErrTwoFactorRequired
	// with a PendingLoginToken instead of a Session. Returns
	// ErrInvalidCredentials (FR-015, generic) for a rejected password, an
	// address no servers were found for, or a server whose address the
	// guarded dialer refused; the log says which. ErrUnavailable propagates
	// as-is. Each ErrInvalidCredentials counts against limits.signin for the
	// address and req.ClientIP (an invalid address for the IP only); once
	// either has reached it, Login returns *ErrTooManyAttempts before any
	// lookup or connection. A correct password resets the address's count.
	Login(ctx context.Context, req LoginRequest) (LoginResult, error)

	// CompleteTwoFactorLogin finishes a login that returned
	// ErrTwoFactorRequired, given the PendingLoginToken and a TOTP code (or
	// an unused recovery code). Returns a LoginResult (Session + a freshly
	// minted access token) on success, exactly like Login's own successful
	// return shape. A wrong code (TOTP or recovery) counts against
	// limits.twoFactor for the pending login's address and clientIP; once
	// either has reached it, the pending login is cancelled and
	// *ErrTooManyAttempts returned.
	CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string, clientIP netip.Addr) (LoginResult, error)

	// Logout deletes the Session identified by token, if any (idempotent).
	Logout(ctx context.Context, token string) error

	// CurrentUser resolves token to the authenticated User, or
	// ErrUnauthenticated if token doesn't map to a live Session. A User the
	// sign-in lists no longer allow has every Session ended
	// and gets ErrSignInRefused, which wraps ErrUnauthenticated.
	CurrentUser(ctx context.Context, token string) (User, error)

	// EndSessions deletes every Session of userID and closes the User's
	// kept-open mail connections: the access checks' answer to a User the
	// sign-in lists no longer allow.
	EndSessions(ctx context.Context, userID string) error

	// ListAccounts returns every Mail Account owned by userID (research.md
	// §7 -- scoped by owner at the query level, not filtered after fetch).
	ListAccounts(ctx context.Context, userID string) ([]AccountSummary, error)

	// SetAccountSignatureDefaults sets accountID's default signatures for
	// new messages and replies; nil is none. An id that isn't
	// one of userID's signatures is a *SignatureFieldError; an account
	// userID doesn't own is ErrMailAccountNotFound.
	SetAccountSignatureDefaults(ctx context.Context, userID string, accountID string, newID *string, replyID *string) (AccountSummary, error)

	// GetUser returns the stored User identified by userID, for handlers
	// whose context User was built from access-token claims and so lacks
	// the stored fields (e.g. SignInAddress). An unknown userID returns an
	// error wrapping ErrUserNotFound.
	GetUser(ctx context.Context, userID string) (User, error)

	// AddAccount validates cfg live (FR-016, same pre-flight-check pattern
	// as internal/smtp.OutgoingMessage.validate) before creating a new,
	// non-primary Mail Account owned by userID. When the IMAP username is
	// refused by the add-account lists it returns ErrAccountNotAllowed
	// before any connection.
	AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error)

	// AddAccountByAddress adds a mailbox from its address and password
	// (specs/016 T012): the add-account lists (ErrAccountNotAllowed, before
	// any lookup or connection), then the servers found as at sign-in
	// (ErrDiscoveryFailed when none), then the IMAP login (ErrInvalidAccount
	// on failure). IMAP and SMTP are stored with the same password. An
	// email that is not an address wraps config.ErrInvalidAddress.
	AddAccountByAddress(ctx context.Context, userID string, email, password string) (AccountSummary, error)

	// RemoveAccount deletes a non-primary Mail Account owned by userID.
	// Returns ErrPrimaryAccountImmutable if accountID is that User's
	// primary account -- there is no force/override parameter;
	// this rejection is unconditional.
	RemoveAccount(ctx context.Context, userID string, accountID string) error

	// UpdateCredentials re-validates cfg live before replacing the
	// stored, encrypted connection secret(s) for accountID (primary or
	// additional -- FR-010), and resets CredentialStatus to "ok" on
	// success.
	UpdateCredentials(ctx context.Context, userID string, accountID string, cfg AccountConfig) error

	// ChangeMailPassword stores password for accountID after an IMAP login
	// with the account's stored servers and username accepts it, for when
	// the mailbox password was changed outside Imapio. A refused password
	// is ErrInvalidCredentials, a server that can't be reached an
	// *imap.ErrUnavailable, an account userID doesn't own
	// ErrMailAccountNotFound, and a sixth refused password for the account
	// within 15 minutes *ErrTooManyAttempts, without trying it.
	ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error

	// EnrollTwoFactor provisions a new pending TOTP secret for userID
	// (data-model.md "Two-Factor Credential" Pending state) and returns a
	// provisioning URI (for QR-code rendering) -- 2FA is not yet enforced
	// at login until VerifyTwoFactor succeeds. Needs proof.Password, or
	// proof.Code while two-factor is on: ErrInvalidCredentials, ErrInvalidCode
	// or *ErrTooManyAttempts otherwise.
	EnrollTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) (TwoFactorEnrollment, error)

	// VerifyTwoFactor confirms a pending enrollment with a real code from
	// the authenticator app, promoting it to active (data-model.md's
	// Pending -> Active transition) and returning the one-time-displayed
	// set of recovery codes.
	VerifyTwoFactor(ctx context.Context, userID string, code string) (recoveryCodes []string, err error)

	// DisableTwoFactor removes userID's own Two-Factor Credential entirely
	// (FR-013). Needs proof.Code while two-factor is on: ErrInvalidCode or
	// *ErrTooManyAttempts otherwise.
	DisableTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) error

	// RegenerateRecoveryCodes replaces userID's existing recovery codes
	// with a fresh set, invalidating the old ones. Needs proof.Code:
	// ErrInvalidCode or *ErrTooManyAttempts otherwise.
	RegenerateRecoveryCodes(ctx context.Context, userID string, proof TwoFactorProof) (recoveryCodes []string, err error)

	// AdminDisableTwoFactor is an administrator-only recovery action
	// (FR-018): adminUserID disables targetUserID's two-factor
	// authentication. Returns ErrNotAdministrator if adminUserID doesn't
	// have the administrator role. Records a Recovery Action
	// Record on success.
	AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error

	// ListRecoveryActions returns the audit trail, restricted to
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

	// PasswordChangeSupported reports whether the person's mail server has a way
	// to change passwords.
	PasswordChangeSupported(ctx context.Context, userID string) (bool, error)

	// PasswordChangedAt returns when the password last changed through Imapio, nil for no record.
	PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error)

	// ChangePassword changes the person's mail password, given a grant, with
	// their own credentials, then updates the stored copy and ends every session but
	// keepSession. It returns ErrInvalidCredentials, *ErrTooManyAttempts,
	// ErrPasswordChangeUnsupported, *mailadmin.ErrRejected or
	// *mailadmin.ErrUnavailable; *imap.ErrUnavailable if checking the current
	// password found the mail server down.
	ChangePassword(ctx context.Context, userID, keepSession string, change PasswordChange) error

	// VerificationOptions says how this person can verify this action.
	VerificationOptions(ctx context.Context, userID string, action VerifyAction) (VerifyOptions, error)
	// SendVerificationCode mails a code to the confirmed recovery address,
	// never the mailbox, which a stolen session can read.
	SendVerificationCode(ctx context.Context, userID string, clientIP netip.Addr) error
	// Verify checks a proof and returns a grant for that one action.
	Verify(ctx context.Context, userID string, req VerifyRequest) (string, error)

	// RecoveryAddress returns the person's recovery address, confirmed and
	// waiting, masked. ErrSystemMailOff when Imapio can't send mail.
	RecoveryAddress(ctx context.Context, userID string) (RecoveryAddressState, error)
	// ChangeRecoveryAddress mails a confirmation link to address, given a
	// grant in proof. The old address keeps working until the link is used.
	// ErrInvalidAddress, ErrSystemMailOff, or the errors of a password check.
	ChangeRecoveryAddress(ctx context.Context, userID string, proof TwoFactorProof, address string) error
	// ConfirmRecoveryAddress makes a confirmation link's address the recovery
	// address. ErrLinkInvalid or *ErrTooManyAttempts.
	ConfirmRecoveryAddress(ctx context.Context, token string, proof TwoFactorProof) error

	// PasswordResetAvailable reports whether "forgot password" can work at all.
	PasswordResetAvailable() bool
	// RequestPasswordReset answers at once, the same for every address, and
	// mails a reset link in the background when the address may reset.
	// *ErrTooManyAttempts or ErrSystemMailOff only.
	RequestPasswordReset(ctx context.Context, email string, clientIP netip.Addr) error
	// ResetPassword sets a new password from a reset link, then ends every
	// session and mails the mailbox a notice. ErrLinkInvalid,
	// ErrResetCodeRequired, ErrInvalidCode, ErrResetUnavailable,
	// *mailadmin.ErrRejected, *mailadmin.ErrUnavailable, *imap.ErrUnavailable
	// or *ErrTooManyAttempts.
	ResetPassword(ctx context.Context, req PasswordReset) error

	// InvitationsAvailable reports whether an administrator can invite here.
	InvitationsAvailable(ctx context.Context, by Inviter) (bool, error)
	// CreateInvitation mails an invitation to a new mailbox to recoveryAddress.
	// ErrNotAdministrator, ErrInvalidAddress, ErrInvitationsOff,
	// ErrDomainNotAllowed, ErrAddressTaken, or the mail server's errors.
	CreateInvitation(ctx context.Context, by Inviter, address, recoveryAddress string) (Invitation, error)
	// ListInvitations returns every invitation kept, newest first.
	ListInvitations(ctx context.Context, by Inviter) ([]Invitation, error)
	// ResendInvitation mails a new link; the old one stops working.
	ResendInvitation(ctx context.Context, by Inviter, id string) error
	// CancelInvitation deletes an invitation, so its link stops working.
	CancelInvitation(ctx context.Context, by Inviter, id string) error
	// AcceptInvitation creates the mailbox with the person's password, signs
	// them in, and confirms their recovery address. The link stays usable until
	// that all worked. ErrLinkInvalid, ErrAddressTaken, *mailadmin.ErrRejected,
	// ErrMailAdminKeyTooPowerful, the errors of Login, or the mail server's.
	AcceptInvitation(ctx context.Context, token, password string, clientIP netip.Addr) (LoginResult, error)
}

// imapConnectFunc abstracts internal/imap.Session.Connect for test
// injection: Login/AddAccount/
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
// rationale, same "no parallel credential-checking path"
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
	userID string
	// subject is the User's sign-in address (or legacy IMAP username): the
	// key its wrong codes are counted under.
	subject   string
	expiresAt time.Time
}

// pendingLoginTTL bounds how long a PendingLoginToken remains usable before
// CompleteTwoFactorLogin must reject it as expired.
const pendingLoginTTL = 5 * time.Minute

// service is the concrete Service implementation.
type service struct {
	store Store
	// keys seals and opens the stored secrets; tokens signs access tokens.
	keys   *secrets.Keyring
	tokens *TokenSigner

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
	// CompleteTwoFactorLogin's consumption of it. See
	// pendingLogin's doc comment for why this is in-memory, not persisted.
	pendingMu sync.Mutex
	pending   map[string]pendingLogin

	// closer, if set, closes kept-open mail-server connections when
	// credentials change, an account is removed or a user logs out
	// (specs/010 FR-008). nil means there is nothing to close.
	closer ConnectionCloser

	// resolver finds the servers for a sign-in address. nil
	// finds none, so only Users with a recorded address can sign in.
	resolver ServerResolver

	// dialFor picks the dialer for each mail-server connection (specs/016
	// R3). nil dials every host directly.
	dialFor DialPolicy

	// lists are the operator's sign-in lists. nil lets
	// every address sign in.
	lists SignInLists

	// addAccountLists are the operator's add-account lists,
	// checked only when a mailbox is added. nil lets every mailbox be added.
	addAccountLists AddAccountLists

	// signInLimit/twoFactorLimit slow repeated failures.
	// nil limits nothing.
	findMailAdmin MailAdminFinder
	signInAt      SignInAtFinder
	// mailer sends Imapio's own mail; webmailFor gives its links' address.
	mailer     SystemMailer
	webmailFor WebmailFinder
	// brandLanguage gives a domain's brand language for system mail; nil means none.
	brandLanguage BrandLanguageFinder
	// background bounds work that outlives its request; nil means none.
	background context.Context
	// resetAddressLimit and resetClientLimit count reset requests, every one,
	// so nobody floods a recovery mailbox; linkLimit counts links that didn't work.
	resetAddressLimit *Limiter
	resetClientLimit  *Limiter
	linkLimit         *Limiter
	sendCodeLimit     *Limiter
	mailPasswordLimit *Limiter
	verifications     verifications
	// inviteKey creates mailboxes in the domains findInvite names.
	inviteKey      string
	findInvite     InvitationFinder
	signInLimit    *Limiter
	twoFactorLimit *Limiter

	// sieve fills in missing Sieve settings at sign-in and add-account
	// (specs/023 R1). nil finds none.
	sieve *SieveFinder
}

// WithSieveFinder makes sign-in and add-account fill in an account's
// missing Sieve settings.
func WithSieveFinder(f *SieveFinder) ServiceOption {
	return func(s *service) { s.sieve = f }
}

// fillSieve gives accountID Sieve settings when it has none, as
// SieveFinder.Fill does. It never fails: a lookup error is logged.
func (s *service) fillSieve(ctx context.Context, userID, accountID, address string) {
	if s.sieve == nil {
		return
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: reading the account for its sieve settings failed", "accountID", accountID, "error", err)
		return
	}
	s.sieve.Fill(ctx, account, address)
}

// WithLimits sets the sign-in and two-factor failure limits. A disabled
// limit (Attempts 0) never refuses.
func WithLimits(l config.Limits) ServiceOption {
	return func(s *service) {
		clock := WithLimiterClock(func() time.Time { return s.now() })
		s.signInLimit = NewLimiter(l.SignIn, clock)
		s.twoFactorLimit = NewLimiter(l.TwoFactor, clock)
	}
}

// addressKey and ipKey are the limiters' keys for an address and a client
// IP; an unknown IP has no key.
func addressKey(addr string) string { return "address:" + addr }

func ipKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	ip = ip.Unmap()
	// One IPv6 client usually holds a whole /64, so the /64 is the client
	// (specs/023 contracts/essentials.md §5); IPv4 stays per address.
	if ip.Is6() {
		if p, err := ip.WithZone("").Prefix(64); err == nil {
			return "ip:" + p.String()
		}
	}
	return "ip:" + ip.String()
}

// SignInLists decides who may sign in. *config.Config
// implements it; the answer comes from memory, never the network.
type SignInLists interface {
	SignInAllowed(address string) bool
}

// WithSignInLists sets the sign-in lists Login, CompleteTwoFactorLogin and
// CurrentUser check.
func WithSignInLists(l SignInLists) ServiceOption {
	return func(s *service) { s.lists = l }
}

// signInAllowed reports whether the sign-in lists let subject (an address,
// or a legacy User's IMAP username) in.
func (s *service) signInAllowed(subject string) bool {
	return s.lists == nil || s.lists.SignInAllowed(subject)
}

// AddAccountLists decides which mailboxes may be added.
// *config.Config implements it; the answer comes from memory.
type AddAccountLists interface {
	AddAccountAllowed(address string) bool
}

// WithAddAccountLists sets the add-account lists AddAccount and
// AddAccountByAddress check. They are not checked again for mailboxes
// already added.
func WithAddAccountLists(l AddAccountLists) ServiceOption {
	return func(s *service) { s.addAccountLists = l }
}

// addAccountAllowed reports whether the add-account lists let mailbox (an
// address, or an IMAP username that is not one) be added. A non-address
// passes only when the allow list is empty or matches everything, and no
// block entry matches everything (the matcher's rule, config.AccessList).
func (s *service) addAccountAllowed(mailbox string) bool {
	return s.addAccountLists == nil || s.addAccountLists.AddAccountAllowed(mailbox)
}

// ServerResolver finds the mail servers for an address. internal/discovery's
// *Resolver implements it.
type ServerResolver interface {
	// Resolve tries the operator configuration, then discovery.
	Resolve(ctx context.Context, address string) (discovery.Result, error)
	// ConfiguredOnly consults the operator configuration only, without
	// network access.
	ConfiguredOnly(address string) (discovery.Result, error)
}

// DialPolicy returns the dialer for a connection to host: nil to dial
// directly (a host the operator configured), or a guarded dialer that
// refuses private addresses (every other host, specs/016 R3).
type DialPolicy func(host string) imap.DialFunc

// WithServerResolver sets how Login finds the servers for an address.
func WithServerResolver(r ServerResolver) ServiceOption {
	return func(s *service) { s.resolver = r }
}

// WithDialPolicy sets the dialer choice for every connection the Service
// makes (sign-in, add-account, credential updates).
func WithDialPolicy(p DialPolicy) ServiceOption {
	return func(s *service) { s.dialFor = p }
}

// dial returns the dialer for host under the Service's DialPolicy.
func (s *service) dial(host string) imap.DialFunc {
	if s.dialFor == nil {
		return nil
	}
	return s.dialFor(host)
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
// UpdateCredentials, ChangeMailPassword, a sign-in that refreshes the
// stored password, RemoveAccount and Logout. A nil closer is ignored.
func WithConnectionCloser(c ConnectionCloser) ServiceOption {
	return func(s *service) { s.closer = c }
}

// NewService constructs a Service backed by store, sealing and opening
// stored secrets with keys and signing access tokens with tokens.
func NewService(store Store, keys *secrets.Keyring, tokens *TokenSigner, opts ...ServiceOption) Service {
	s := &service{
		store:             store,
		keys:              keys,
		tokens:            tokens,
		sessionDuration:   DefaultSessionDuration,
		now:               time.Now,
		connectIMAP:       defaultIMAPConnect,
		connectSMTP:       defaultSMTPConnect,
		connectSieve:      defaultSieveConnect,
		pending:           make(map[string]pendingLogin),
		resetAddressLimit: NewLimiter(resetAddressLimit),
		resetClientLimit:  NewLimiter(resetClientLimit),
		linkLimit:         NewLimiter(badLinkLimit),
		sendCodeLimit:     NewLimiter(sendCodeLimit),
		mailPasswordLimit: NewLimiter(mailPasswordLimit),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Login implements Service.Login.
func (s *service) Login(ctx context.Context, req LoginRequest) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	ip := ipKey(req.ClientIP)
	addr, err := config.NormalizeAddress(req.Email)
	if err != nil {
		// Counted against the client only: there is no address to count.
		if _, wait, ok := s.signInLimit.Acquire(ip); !ok {
			return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", "", wait)
		}
		slog.Default().InfoContext(ctx, "auth: login refused: not an email address")
		return LoginResult{}, ErrInvalidCredentials
	}
	// The limit comes before the lists, any lookup and any connection
	// (data-model.md "Sign-in order"). The attempt counts as a failure
	// unless it is handed back below.
	attempt, wait, ok := s.signInLimit.Acquire(addressKey(addr), ip)
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", addr, wait)
	}
	// The address is checked before the password, so a mailbox is never asked
	// for it where it can't sign in. A refusal stays counted: the administrator
	// lookup behind it answers whether an address is an administrator's.
	if err := s.checkSignInAddress(ctx, addr, req.Host); err != nil {
		var wrong *ErrWrongAddress
		if !errors.As(err, &wrong) {
			attempt.Release()
		}
		return LoginResult{}, err
	}
	result, err := s.login(ctx, addr, req.Password)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		// A failure: the attempt stays counted.
	case err == nil, errors.As(err, new(*ErrTwoFactorRequired)):
		// The password was right: the address starts over; the client's
		// count only loses this attempt.
		attempt.Release()
		s.signInLimit.Reset(addressKey(addr))
	default:
		// The server or the database failed, not the person.
		attempt.Release()
	}
	return result, err
}

// tooManyAttempts logs a refusal by a failure limit and returns its error.
func (s *service) tooManyAttempts(ctx context.Context, limit, addr string, wait time.Duration) error {
	slog.Default().InfoContext(ctx, "auth: login refused: too many failed attempts", "limit", limit, "domain", domainOf(addr), "retryAfter", wait.String())
	return &ErrTooManyAttempts{RetryAfter: wait}
}

// login is Login after normalisation and the failure limit.
func (s *service) login(ctx context.Context, addr, password string) (LoginResult, error) {
	// The sign-in lists come before any lookup, resolve or connection
	// (specs/016 T008, FR-007): a refused domain never reaches discovery.
	if !s.signInAllowed(addr) {
		slog.Default().InfoContext(ctx, "auth: login refused: the sign-in lists do not allow the address", "domain", domainOf(addr))
		return LoginResult{}, ErrInvalidCredentials
	}

	target, err := s.signInTarget(ctx, addr)
	if err != nil {
		return LoginResult{}, err
	}

	if err := s.connectIMAP(ctx, target.sessionConfig(password, s.dial(target.imap.host))); err != nil {
		var unavailable *imap.ErrUnavailable
		switch {
		case errors.Is(err, discovery.ErrBlockedAddress):
			slog.Default().WarnContext(ctx, "auth: login refused: the mail server's address is not allowed", "domain", domainOf(addr), "imapHost", target.imap.host)
			return LoginResult{}, ErrInvalidCredentials
		case errors.As(err, &unavailable):
			// Infrastructure problem, not a credentials problem --
			// propagate as-is.
			return LoginResult{}, err
		}
		// Everything else (ErrReauthRequired, a dial-succeeded-but-login-
		// rejected failure, or any other connect failure) is FR-015's
		// deliberately generic "invalid credentials".
		slog.Default().InfoContext(ctx, "auth: login refused: the mail server did not accept the sign-in", "domain", domainOf(addr), "error", err)
		return LoginResult{}, ErrInvalidCredentials
	}

	user, err := s.recordSignIn(ctx, addr, target, password)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: %w", err)
	}
	// Bounded by discovery's own 3 s limit; never fails the sign-in.
	s.fillSieve(ctx, user.ID, user.PrimaryAccountID, addr)

	cred, hasCred, err := s.store.GetTwoFactorCredential(ctx, user.ID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: %w", err)
	}
	if hasCred && len(cred.TOTPSecretEncrypted) > 0 {
		token, err := s.beginPendingLogin(user.ID, user.SignInSubject())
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

// mailServer is one server's connection settings and login name.
type mailServer struct {
	host     string
	port     int
	tls      imap.TLSMode
	username string
}

func serverFrom(e config.Endpoint, username string) mailServer {
	return mailServer{host: e.Host, port: e.Port, tls: imap.TLSMode(e.TLS), username: username}
}

// storedSMTP returns account's SMTP settings, or false when any is missing.
func storedSMTP(a MailAccount) (mailServer, bool) {
	if a.SMTPHost == nil || a.SMTPPort == nil || a.SMTPTLSMode == nil || a.SMTPUsername == nil || a.SMTPSecretEncrypted == nil {
		return mailServer{}, false
	}
	return mailServer{host: *a.SMTPHost, port: *a.SMTPPort, tls: *a.SMTPTLSMode, username: *a.SMTPUsername}, true
}

// signIn is who is signing in and with which servers, decided before the
// password is checked.
type signIn struct {
	user    User        // zero for a new User
	primary MailAccount // the existing User's primary account
	exists  bool

	imap mailServer // the server the password is checked against
	// updateIMAP: imap replaces the primary account's stored IMAP settings.
	updateIMAP bool
	// smtp, when set, is stored as the account's SMTP settings (with the
	// sign-in password): always for a new User; for an existing one when a
	// `servers` entry differs from what is stored, or nothing is stored.
	smtp *mailServer
}

func (t signIn) sessionConfig(password string, dial imap.DialFunc) imap.SessionConfig {
	return imap.SessionConfig{
		AccountID: t.primary.ID,
		Host:      t.imap.host,
		Port:      t.imap.port,
		TLSMode:   t.imap.tls,
		Username:  t.imap.username,
		Secret:    password,
		Dial:      dial,
	}
}

// signInTarget finds the User for addr and the servers to check the password
// against (data-model.md "Sign-in order"). Nothing is written.
func (s *service) signInTarget(ctx context.Context, addr string) (signIn, error) {
	user, err := s.store.FindUserBySignInAddress(ctx, addr)
	if err == nil {
		return s.existingSignIn(ctx, addr, user)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}

	res, err := s.resolve(ctx, addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return signIn{}, ctxErr
		}
		slog.Default().InfoContext(ctx, "auth: login refused: no mail servers found for the domain", "domain", domainOf(addr), "error", err)
		return signIn{}, ErrInvalidCredentials
	}

	user, err = s.store.FindUserByPrimaryIMAP(ctx, res.IMAP.Host, res.Username)
	if err == nil {
		return s.existingSignIn(ctx, addr, user)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	smtpServer := serverFrom(res.SMTP, res.Username)
	return signIn{imap: serverFrom(res.IMAP, res.Username), smtp: &smtpServer}, nil
}

// existingSignIn checks the password against the stored IMAP settings,
// unless a `servers` entry for the domain overrides them (research R4), and
// fills a missing SMTP server from the configuration.
func (s *service) existingSignIn(ctx context.Context, addr string, user User) (signIn, error) {
	// The User keeps the address they first signed in with (recordSignIn),
	// so that is what every later request is checked against: an alias of
	// an address the lists refuse doesn't get in either.
	if user.SignInAddress != nil && !s.signInAllowed(*user.SignInAddress) {
		slog.Default().InfoContext(ctx, "auth: login refused: the sign-in lists do not allow the user's address", "domain", domainOf(*user.SignInAddress))
		return signIn{}, ErrInvalidCredentials
	}
	primary, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	t := signIn{
		user:    user,
		primary: primary,
		exists:  true,
		imap:    mailServer{host: primary.IMAPHost, port: primary.IMAPPort, tls: primary.IMAPTLSMode, username: primary.IMAPUsername},
	}

	res, err := s.configuredOnly(addr)
	if errors.Is(err, discovery.ErrNotFound) {
		return t, nil
	}
	if err != nil {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	configuredSMTP := serverFrom(res.SMTP, res.Username)
	stored, hasSMTP := storedSMTP(primary)
	if res.Overrides() {
		if configuredIMAP := serverFrom(res.IMAP, res.Username); configuredIMAP != t.imap {
			t.imap = configuredIMAP
			t.updateIMAP = true
		}
		if !hasSMTP || stored != configuredSMTP {
			t.smtp = &configuredSMTP
		}
	} else if !hasSMTP {
		t.smtp = &configuredSMTP
	}
	return t, nil
}

func (s *service) resolve(ctx context.Context, addr string) (discovery.Result, error) {
	if s.resolver == nil {
		return discovery.Result{}, discovery.ErrNotFound
	}
	return s.resolver.Resolve(ctx, addr)
}

func (s *service) configuredOnly(addr string) (discovery.Result, error) {
	if s.resolver == nil {
		return discovery.Result{}, discovery.ErrNotFound
	}
	return s.resolver.ConfiguredOnly(addr)
}

// recordSignIn stores what a successful sign-in decided: a new User, or an
// existing one's changed servers and its sign-in address.
func (s *service) recordSignIn(ctx context.Context, addr string, t signIn, password string) (User, error) {
	account := MailAccount{
		ID:           t.primary.ID,
		IMAPHost:     t.imap.host,
		IMAPPort:     t.imap.port,
		IMAPTLSMode:  t.imap.tls,
		IMAPUsername: t.imap.username,
	}
	if !t.exists {
		// The secrets name their row, so a new account's id is chosen first.
		id, err := NewRowID()
		if err != nil {
			return User{}, err
		}
		account.ID = id
	}
	if t.smtp != nil {
		secret, err := s.keys.Seal([]byte(password), SMTPSecretColumn.AD(account.ID))
		if err != nil {
			return User{}, fmt.Errorf("encrypt smtp secret: %w", err)
		}
		host, port, mode, username := t.smtp.host, t.smtp.port, t.smtp.tls, t.smtp.username
		account.SMTPHost, account.SMTPPort, account.SMTPTLSMode, account.SMTPUsername = &host, &port, &mode, &username
		account.SMTPSecretEncrypted = secret
	}

	user := t.user
	if !t.exists {
		secret, err := s.keys.Seal([]byte(password), IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return User{}, fmt.Errorf("encrypt secret: %w", err)
		}
		account.IMAPSecretEncrypted = secret
		account.CredentialStatus = CredentialStatusOK
		user, _, err = s.store.CreateSignedInUser(ctx, account, addr)
		if errors.Is(err, ErrSignInAddressTaken) {
			// Another first sign-in for this address won the race: sign in
			// as the User it created.
			user, err = s.store.FindUserBySignInAddress(ctx, addr)
		}
		if err != nil {
			return User{}, fmt.Errorf("create user: %w", err)
		}
	} else if t.updateIMAP || t.smtp != nil {
		if err := s.store.UpdateMailAccountServers(ctx, user.ID, t.primary.ID, account); err != nil {
			return User{}, fmt.Errorf("update servers: %w", err)
		}
		slog.Default().InfoContext(ctx, "auth: login updated the account's servers from the operator configuration",
			"accountID", t.primary.ID, "imapHost", t.imap.host, "imapChanged", t.updateIMAP, "smtpSet", t.smtp != nil)
	}
	if t.exists {
		// The password just opened the mailbox, so it is the mailbox's
		// password now, even if it was changed outside Imapio since the
		// last sign-in.
		if err := s.refreshPassword(ctx, user.ID, t.primary, t.imap.username, password, t.smtp != nil); err != nil {
			return User{}, fmt.Errorf("refresh password: %w", err)
		}
	}

	// Only a User without an address gets this one: a User found by host
	// and username through another address (an alias of the same mailbox)
	// keeps the address they first signed in with.
	if user.SignInAddress == nil {
		if err := s.store.SetSignInAddress(ctx, user.ID, addr); err != nil {
			return User{}, fmt.Errorf("record sign-in address: %w", err)
		}
		recorded := addr
		user.SignInAddress = &recorded
	}
	return user, nil
}

func domainOf(addr string) string {
	_, d, _ := strings.Cut(addr, "@")
	return d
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
		SignIn:          user.SignInSubject(),
	}
	token, err = s.tokens.MintAccessToken(claims)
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
func (s *service) beginPendingLogin(userID, subject string) (string, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return "", err
	}

	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]pendingLogin)
	}
	s.pending[token] = pendingLogin{userID: userID, subject: subject, expiresAt: s.now().Add(pendingLoginTTL)}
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
func (s *service) CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string, clientIP netip.Addr) (LoginResult, error) {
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
	result, wrongCode, err := s.completeTwoFactorLogin(ctx, pendingLoginToken, pending.userID, code)
	if !wrongCode {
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

	// The lists are checked again: the User may have been blocked between
	// the password and the code.
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: %w", err)
	}
	if subject := user.SignInSubject(); !s.signInAllowed(subject) {
		s.consumePendingLogin(pendingLoginToken)
		slog.Default().InfoContext(ctx, "auth: two-factor login refused: the sign-in lists do not allow the user", "domain", domainOf(subject))
		return LoginResult{}, false, ErrInvalidCredentials
	}

	if s.verifyTOTPOrRecoveryCode(ctx, userID, cred, code) {
		s.consumePendingLogin(pendingLoginToken)
		session, err := s.issueSession(ctx, userID)
		if err != nil {
			return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: issue session: %w", err)
		}

		accessToken, accessTokenExpiresAt, err := s.mintAccessToken(user)
		if err != nil {
			return LoginResult{}, false, fmt.Errorf("auth: complete two-factor login: mint access token: %w", err)
		}

		return LoginResult{
			Session:              session,
			AccessToken:          accessToken,
			AccessTokenExpiresAt: accessTokenExpiresAt,
		}, false, nil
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
// (which it consumes on match -- single-use per data-model.md).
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

// Logout implements Service.Logout: idempotent, per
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

// CurrentUser implements Service.CurrentUser: missing and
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

	// A session outlives a restart; the lists loaded at this start decide
	// (specs/016 R5).
	if subject := user.SignInSubject(); !s.signInAllowed(subject) {
		slog.Default().InfoContext(ctx, "auth: session ended: the sign-in lists do not allow the user", "userID", user.ID, "domain", domainOf(subject))
		if err := s.EndSessions(ctx, user.ID); err != nil {
			return User{}, fmt.Errorf("auth: current user: %w", err)
		}
		return User{}, ErrSignInRefused
	}

	if cred, ok, err := s.store.GetTwoFactorCredential(ctx, user.ID); err == nil && ok && len(cred.TOTPSecretEncrypted) > 0 {
		user.TwoFactorEnabled = true
	}

	return user, nil
}

// EndSessions implements Service.EndSessions.
func (s *service) EndSessions(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.DeleteSessionsForUser(ctx, userID); err != nil {
		return fmt.Errorf("auth: end sessions: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "end sessions", func() error { return s.closer.CloseUser(ctx, userID) })
	}
	return nil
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
		NewSignatureID:   a.NewSignatureID,
		ReplySignatureID: a.ReplySignatureID,
	}
}

// MaxSignatures is how many signatures one User keeps (specs/021
// contracts/compose-api.md).
const MaxSignatures = 20

// SetAccountSignatureDefaults implements Service.SetAccountSignatureDefaults.
func (s *service) SetAccountSignatureDefaults(ctx context.Context, userID string, accountID string, newID *string, replyID *string) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	signatures, err := s.store.ListSignatures(ctx, userID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	owned := make(map[string]bool, len(signatures))
	for _, sig := range signatures {
		owned[sig.ID] = true
	}
	if newID != nil && !owned[*newID] {
		return AccountSummary{}, &SignatureFieldError{Field: "newSignatureId"}
	}
	if replyID != nil && !owned[*replyID] {
		return AccountSummary{}, &SignatureFieldError{Field: "replySignatureId"}
	}
	if err := s.store.SetMailAccountSignatureDefaults(ctx, userID, accountID, newID, replyID); err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	return toAccountSummary(account), nil
}

// GetUser implements Service.GetUser.
func (s *service) GetUser(ctx context.Context, userID string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return User{}, fmt.Errorf("auth: get user %q: %w", userID, err)
	}
	return user, nil
}

// ListAccounts implements Service.ListAccounts: scoped to
// userID at the Store query level.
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

// AddAccount implements Service.AddAccount: live-validates
// every configured protocol (IMAP required, SMTP/Sieve optional -- FR-016)
// via the same imapConnectFunc/smtpConnectFunc/sieveConnectFunc seams
// Login/research.md §6 established, wrapping any live-check failure in
// ErrInvalidAccount before ever writing to Store -- no partial/invalid row
// is ever persisted.
func (s *service) AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}

	// The IMAP username stands for the mailbox. Normalised when it is an
	// address; otherwise the matcher's rule for non-addresses applies.
	mailbox := cfg.IMAP.Username
	if addr, err := config.NormalizeAddress(mailbox); err == nil {
		mailbox = addr
	}
	if !s.addAccountAllowed(mailbox) {
		slog.Default().InfoContext(ctx, "auth: add account refused: the add-account lists do not allow the mailbox", "domain", domainOf(mailbox))
		return AccountSummary{}, ErrAccountNotAllowed
	}
	return s.addAccount(ctx, userID, cfg, true, mailbox)
}

// AddAccountByAddress implements Service.AddAccountByAddress (specs/016
// T012). Attempts are not counted by the sign-in limiter: the caller is
// already signed in.
func (s *service) AddAccountByAddress(ctx context.Context, userID string, email, password string) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	addr, err := config.NormalizeAddress(email)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	// The lists come before any lookup, resolve or connection.
	if !s.addAccountAllowed(addr) {
		slog.Default().InfoContext(ctx, "auth: add account refused: the add-account lists do not allow the address", "domain", domainOf(addr))
		return AccountSummary{}, ErrAccountNotAllowed
	}

	res, err := s.resolve(ctx, addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return AccountSummary{}, ctxErr
		}
		slog.Default().InfoContext(ctx, "auth: add account: no mail servers found for the domain", "domain", domainOf(addr), "error", err)
		return AccountSummary{}, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	}

	// Like sign-in, only the IMAP login checks the password; the SMTP server
	// is stored with the same login (research R7). Discovery has already
	// seen it answer, and a `servers` or `default` entry is the operator's.
	return s.addAccount(ctx, userID, AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host: res.IMAP.Host, Port: res.IMAP.Port, TLSMode: imap.TLSMode(res.IMAP.TLS),
			Username: res.Username, Secret: password,
		},
		SMTP: &SMTPConnectionConfig{
			Host: res.SMTP.Host, Port: res.SMTP.Port, TLSMode: imap.TLSMode(res.SMTP.TLS),
			Username: res.Username, Secret: password,
		},
	}, false, addr)
}

// addAccount checks cfg live and stores it. checkSMTP false stores cfg.SMTP
// without connecting to it. address is the mailbox's address (or its login
// when that is not one); without cfg.Sieve, the account's Sieve server is
// looked up for it.
func (s *service) addAccount(ctx context.Context, userID string, cfg AccountConfig, checkSMTP bool, address string) (AccountSummary, error) {
	imapCfg := imap.SessionConfig{
		Host:     cfg.IMAP.Host,
		Port:     cfg.IMAP.Port,
		TLSMode:  cfg.IMAP.TLSMode,
		Username: cfg.IMAP.Username,
		Secret:   cfg.IMAP.Secret,
		Dial:     s.dial(cfg.IMAP.Host),
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return AccountSummary{}, &ErrInvalidAccount{Err: err}
	}

	// The secrets name their row, so the account's id is chosen first.
	accountID, err := NewRowID()
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	account := MailAccount{
		ID:               accountID,
		OwnerUserID:      userID,
		IMAPHost:         cfg.IMAP.Host,
		IMAPPort:         cfg.IMAP.Port,
		IMAPTLSMode:      cfg.IMAP.TLSMode,
		IMAPUsername:     cfg.IMAP.Username,
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.keys.Seal([]byte(cfg.IMAP.Secret), IMAPSecretColumn.AD(accountID))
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
			Dial:     s.dial(cfg.SMTP.Host),
		}
		if checkSMTP {
			if err := s.connectSMTP(ctx, smtpCfg); err != nil {
				return AccountSummary{}, &ErrInvalidAccount{Err: err}
			}
		}

		smtpSecretEncrypted, err := s.keys.Seal([]byte(cfg.SMTP.Secret), SMTPSecretColumn.AD(accountID))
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
			Dial:     s.dial(cfg.Sieve.Host),
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return AccountSummary{}, &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.keys.Seal([]byte(cfg.Sieve.Secret), SieveSecretColumn.AD(accountID))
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
	if s.sieve != nil {
		s.sieve.Fill(ctx, created, address)
	}

	return toAccountSummary(created), nil
}

// RemoveAccount implements Service.RemoveAccount: the
// primary-account immutability check is unconditional -- no force/override
// parameter exists anywhere on this interface.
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

// UpdateCredentials implements Service.UpdateCredentials:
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
		Dial:      s.dial(stored.IMAPHost),
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return &ErrInvalidAccount{Err: err}
	}

	// Nil SMTP/Sieve secrets tell Store.UpdateMailAccountCredentials to
	// keep the stored ones.
	account := MailAccount{
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.keys.Seal([]byte(cfg.IMAP.Secret), IMAPSecretColumn.AD(accountID))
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
			Dial:     s.dial(*stored.SMTPHost),
		}
		if err := s.connectSMTP(ctx, smtpCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		smtpSecretEncrypted, err := s.keys.Seal([]byte(cfg.SMTP.Secret), SMTPSecretColumn.AD(accountID))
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
			Dial:     s.dial(*stored.SieveHost),
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.keys.Seal([]byte(cfg.Sieve.Secret), SieveSecretColumn.AD(accountID))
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

// mailPasswordLimit counts refused passwords per account on
// ChangeMailPassword: each is a failed login at the mail server, which may
// ban Imapio's address after too many.
var mailPasswordLimit = config.Limit{Attempts: 5, Window: 15 * time.Minute}

// ChangeMailPassword implements Service.ChangeMailPassword.
func (s *service) ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stored, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: change mail password: %w", err)
	}
	// After the ownership check, so nobody can use up another person's
	// tries. The attempt counts as refused unless it is handed back below.
	attempt, wait, ok := s.mailPasswordLimit.Acquire("account:" + accountID)
	if !ok {
		return s.tooManyAttempts(ctx, "mail-password", "", wait)
	}
	err = s.connectIMAP(ctx, imap.SessionConfig{
		AccountID: accountID,
		Host:      stored.IMAPHost,
		Port:      stored.IMAPPort,
		TLSMode:   stored.IMAPTLSMode,
		Username:  stored.IMAPUsername,
		Secret:    password,
		Dial:      s.dial(stored.IMAPHost),
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			attempt.Release()
			return ctxErr
		}
		var unavailable *imap.ErrUnavailable
		if errors.As(err, &unavailable) {
			attempt.Release()
			return err
		}
		slog.Default().InfoContext(ctx, "auth: mail password refused by the mail server", "accountID", accountID, "error", err)
		return ErrInvalidCredentials
	}
	attempt.Release()
	if err := s.refreshPassword(ctx, userID, stored, stored.IMAPUsername, password, false); err != nil {
		return fmt.Errorf("auth: change mail password: %w", err)
	}
	return nil
}

// refreshPassword stores password, which the mail server just accepted for
// account's IMAP login as imapUsername, as the account's IMAP password, and
// as its SMTP and ManageSieve password where those log in with the same
// username (a different username is a different password, which this
// login says nothing about). smtpStored means the caller already wrote the
// SMTP password. The account's status becomes ok. Nothing is written when
// the stored password already matched and the status is ok.
//
// Kept-open connections still hold the old password, so they are closed
// after any write; they reconnect with the new one on the next request.
func (s *service) refreshPassword(ctx context.Context, userID string, account MailAccount, imapUsername, password string, smtpStored bool) error {
	current, err := s.keys.Open(account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID))
	if err != nil {
		// Unreadable (say, under an earlier key): the accepted password
		// replaces it.
		slog.Default().WarnContext(ctx, "auth: stored IMAP password unreadable; replacing it", "accountID", account.ID, "error", err)
	}
	if err == nil && subtle.ConstantTimeCompare(current, []byte(password)) == 1 {
		if account.CredentialStatus != CredentialStatusNeedsUpdate {
			return nil
		}
		if err := s.store.SetMailAccountCredentialStatus(ctx, userID, account.ID, CredentialStatusOK); err != nil {
			return fmt.Errorf("set credential status: %w", err)
		}
		s.closeAccountConnections(ctx, account.ID)
		return nil
	}

	update := MailAccount{CredentialStatus: CredentialStatusOK}
	if update.IMAPSecretEncrypted, err = s.keys.Seal([]byte(password), IMAPSecretColumn.AD(account.ID)); err != nil {
		return fmt.Errorf("encrypt imap secret: %w", err)
	}
	if !smtpStored && account.SMTPUsername != nil && *account.SMTPUsername == imapUsername {
		if update.SMTPSecretEncrypted, err = s.keys.Seal([]byte(password), SMTPSecretColumn.AD(account.ID)); err != nil {
			return fmt.Errorf("encrypt smtp secret: %w", err)
		}
	}
	if account.SieveUsername != nil && *account.SieveUsername == imapUsername {
		if update.SieveSecretEncrypted, err = s.keys.Seal([]byte(password), SieveSecretColumn.AD(account.ID)); err != nil {
			return fmt.Errorf("encrypt sieve secret: %w", err)
		}
	}
	if err := s.store.UpdateMailAccountCredentials(ctx, userID, account.ID, update); err != nil {
		return fmt.Errorf("store password: %w", err)
	}
	slog.Default().InfoContext(ctx, "auth: stored the mail password the mail server accepted", "accountID", account.ID,
		"smtp", update.SMTPSecretEncrypted != nil, "sieve", update.SieveSecretEncrypted != nil)
	s.closeAccountConnections(ctx, account.ID)
	return nil
}

// closeAccountConnections closes accountID's kept-open connections, when
// there is a closer.
func (s *service) closeAccountConnections(ctx context.Context, accountID string) {
	if s.closer != nil {
		s.closeConnections(ctx, "password changed", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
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
// provisions a new pending TOTP secret (data-model.md's (no row)/Active ->
// Pending transition) without touching any existing Active credential's
// TOTPSecretEncrypted -- 2FA remains enforced at login (if it already was)
// until VerifyTwoFactor confirms the new secret.
func (s *service) EnrollTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) (TwoFactorEnrollment, error) {
	if err := ctx.Err(); err != nil {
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
// (FR-013, data-model.md's Active -> (no row) transition). Idempotent, like
// Logout -- disabling when 2FA isn't enabled simply succeeds.
func (s *service) DisableTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) error {
	if err := ctx.Err(); err != nil {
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

// RegenerateRecoveryCodes implements Service.RegenerateRecoveryCodes
// (tasks.md T037): replaces userID's existing recovery codes with a fresh
// set, invalidating the old ones. Requires an Active Two-Factor
// Credential -- ErrTwoFactorNotEnabled otherwise.
func (s *service) RegenerateRecoveryCodes(ctx context.Context, userID string, proof TwoFactorProof) ([]string, error) {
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

// requireAdministrator resolves adminUserID and confirms it currently has
// the administrator role, per data-model.md's Recovery Action Record
// validation rule ("AdministratorUserID MUST reference a User with
// IsAdministrator = true at the time of the action, enforced in the service
// layer, not just the schema") -- re-verified here rather than trusted from
// the caller. Any lookup failure is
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
// Action Record as the last step, so the audit trail is only ever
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

	if err := s.clearTwoFactor(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: %w", err)
	}
	s.sendTwoFactorOffNotice(ctx, targetUserID)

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
