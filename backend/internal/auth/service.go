package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// LoginRequest is what a person signs in with: an address and a
// password. The mail servers come from the operator configuration or
// discovery, never from the request.
type LoginRequest struct {
	Email    string
	Password string // never logged
	// ClientIP is who is signing in, for the failure limits. The zero
	// value counts against the address only.
	ClientIP netip.Addr
	// Host is the address the request came to, such as mail.example.org, for
	// domains that sign in only at their own. Empty when not from a browser.
	Host string
	// Origin is the page's origin (https://host[:port]), whose host is the
	// passkey relying party; empty asks for no passkey.
	Origin string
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
	// SetupRequired means the person must set up a second factor before
	// anything else (User.SecondFactorSetup).
	SetupRequired bool
}

// AccountSummary is the caller-facing view of a Mail Account -- never
// includes any Secret field.
type AccountSummary struct {
	ID               string
	IMAPUsername     string
	IsPrimary        bool
	CredentialStatus string // "ok" | "needs_update"
	// SignIn is how the account signs in: SignInPassword, SignInEigenpost,
	// SignInGoogle or SignInMicrosoft.
	SignIn string
	// NoServerSieve means the account's mail server offers no filters or
	// auto-reply: it has no ManageSieve, none configured and none found.
	NoServerSieve    bool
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

// Service is the account-management capability internal/api consumes.
// All methods respect ctx cancellation.
type Service interface {
	// Login signs a person in by address and password, in this order: the
	// address is normalised (an invalid
	// one is ErrInvalidCredentials, with no lookup and no connection); the
	// User is found by sign-in address, else the servers are resolved and
	// the User found by (IMAP host, IMAP username) and the address
	// recorded, else a new User + primary Mail Account (IMAP and SMTP from
	// the resolver, one password for both) is created. A `servers` entry
	// for the domain overrides an existing primary account's stored
	// settings, and a primary account without SMTP gets the
	// configured one; both are stored once the password checks out.
	// The password is checked live against the IMAP server. If the User has
	// an active Two-Factor Credential, Login returns ErrTwoFactorRequired
	// with a PendingLoginToken instead of a Session. Returns
	// ErrInvalidCredentials (deliberately generic) for a rejected password, an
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

	// CompleteTwoFactorPasskey finishes a login that returned
	// ErrTwoFactorRequired with a passkey (the browser's PublicKeyCredential
	// as JSON), for a mailbox whose second factor the bundled server keeps.
	// Errors as CompleteTwoFactorLogin.
	CompleteTwoFactorPasskey(ctx context.Context, pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (LoginResult, error)

	// SendTwoFactorEmail has the bundled server mail a code to the recovery
	// address of a login that returned ErrTwoFactorRequired with the "email"
	// factor; the pending login stays valid. *ErrTooManyAttempts past the
	// mail server's sending limit; ErrInvalidCredentials for a pending login
	// that is unknown, ended or has no email factor.
	SendTwoFactorEmail(ctx context.Context, pendingLoginToken string, clientIP netip.Addr) error
	// CompleteTwoFactorEmail finishes such a login with the code mailed.
	// Errors as CompleteTwoFactorLogin.
	CompleteTwoFactorEmail(ctx context.Context, pendingLoginToken, code string, clientIP netip.Addr) (LoginResult, error)

	// PasskeysAvailable reports whether people may sign in with a passkey:
	// the bundled server's identity service is set up.
	PasskeysAvailable() bool
	// PasskeyOptions starts a sign-in with a passkey alone from the page at
	// origin. ErrPasskeysOff when passkeys aren't set up or origin isn't a
	// page's; *ErrTooManyAttempts; *imap.ErrUnavailable.
	PasskeyOptions(ctx context.Context, origin string) (PasskeyChallenge, error)
	// PasskeyLogin signs in with a passkey alone, as Login does with a
	// password: the client's sign-in limit, the address's own webmail
	// (*ErrWrongAddress) and the access rules once the mail server named the
	// mailbox. Every refusal is ErrInvalidCredentials.
	PasskeyLogin(ctx context.Context, req PasskeyLogin) (LoginResult, error)

	// SecondFactorAccount returns userID's primary account when the bundled
	// server keeps its second factor, else ErrFactorsNotOnServer.
	SecondFactorAccount(ctx context.Context, userID string) (MailAccount, error)
	// SecondFactorSetup reports whether userID must set up a second factor
	// before anything else.
	SecondFactorSetup(ctx context.Context, userID string) (bool, error)
	// EmailFactorAddress returns where the bundled server sends the codes of
	// userID's email factor, unmasked: their confirmed recovery address, and
	// confirmed true; without one, requested, which ErrInvalidAddress refuses
	// when empty, malformed or one of their own mailboxes.
	EmailFactorAddress(ctx context.Context, userID, requested string) (address string, confirmed bool, err error)
	// AdoptRecoveryAddress makes address, which an emailed code just proved
	// the person reads, their confirmed recovery address, and cancels any
	// change waiting for its link.
	AdoptRecoveryAddress(ctx context.Context, userID, address string) error
	// SignOutMailbox ends the sessions and assistant connections of everyone
	// holding mailbox on the bundled server, after an administrator reset its
	// factors. ErrNotAdministrator unless adminUserID is one.
	SignOutMailbox(ctx context.Context, adminUserID, mailbox string) error

	// Logout deletes the Session identified by token, if any (idempotent).
	Logout(ctx context.Context, token string) error

	// CurrentUser resolves token to the authenticated User, or
	// ErrUnauthenticated if token doesn't map to a live Session. A User the
	// access rules no longer let sign in has every Session ended
	// and gets ErrSignInRefused, which wraps ErrUnauthenticated.
	CurrentUser(ctx context.Context, token string) (User, error)

	// EndSessions deletes every Session of userID and closes the User's
	// kept-open mail connections: the access checks' answer to a User the
	// rules no longer let sign in.
	EndSessions(ctx context.Context, userID string) error

	// ListSignIns returns userID's sign-ins of the last SignInsKeep, newest
	// first, at most MaxSignIns; the one that started currentSession is
	// marked Current.
	ListSignIns(ctx context.Context, userID, currentSession string) ([]SignIn, error)

	// EndOtherSessions signs out every session of userID but keepSession and
	// returns how many ended.
	EndOtherSessions(ctx context.Context, userID, keepSession string) (int, error)

	// ListSessions returns userID's live sessions, the one with token
	// currentSession first and marked Current, then by last activity, newest
	// first.
	ListSessions(ctx context.Context, userID, currentSession string) ([]LiveSession, error)

	// EndSession signs out userID's session sessionID: ErrCurrentSession
	// when it is currentSession's, ErrSessionNotFound when userID has no
	// such live session.
	EndSession(ctx context.Context, userID, sessionID, currentSession string) error

	// TouchSession notes a request of userID's session token, with the
	// client WithSignInClient carried, at most once every
	// SessionActivityEvery per session. A failure is logged: the request
	// doesn't depend on it.
	TouchSession(ctx context.Context, userID, token string)

	// ListAccounts returns every Mail Account owned by userID (scoped by
	// owner at the query level, not filtered after fetch).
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

	// AddAccount validates cfg live (same pre-flight-check pattern
	// as internal/smtp.OutgoingMessage.validate) before creating a new,
	// non-primary Mail Account owned by userID. When the IMAP username is
	// refused by the access rules it returns ErrAccountNotAllowed, or
	// *ErrExternalAccountOff when an outside service's rule decided, before
	// any connection.
	AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error)

	// AddAccountByAddress adds a mailbox from its address and password
	// in this order: the access rules (ErrAccountNotAllowed or
	// *ErrExternalAccountOff, before any resolve or connection), then the servers found as at sign-in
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
	// additional alike), and resets CredentialStatus to "ok" on
	// success.
	UpdateCredentials(ctx context.Context, userID string, accountID string, cfg AccountConfig) error

	// ChangeMailPassword stores password for accountID after an IMAP login
	// with the account's stored servers and username accepts it, for when
	// the mailbox password was changed outside Eigenpost. A refused password
	// is ErrInvalidCredentials, a server that can't be reached an
	// *imap.ErrUnavailable, an account userID doesn't own
	// ErrMailAccountNotFound, and a sixth refused password for the account
	// within 15 minutes *ErrTooManyAttempts, without trying it.
	ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error

	// EnrollTwoFactor provisions a new pending TOTP secret for userID
	// and returns a
	// provisioning URI (for QR-code rendering) -- 2FA is not yet enforced
	// at login until VerifyTwoFactor succeeds. Needs proof.Password, or
	// proof.Code while two-factor is on: ErrInvalidCredentials, ErrInvalidCode
	// or *ErrTooManyAttempts otherwise.
	EnrollTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) (TwoFactorEnrollment, error)

	// VerifyTwoFactor confirms a pending enrollment with a real code from
	// the authenticator app, promoting it to active and returning the
	// one-time-displayed
	// set of recovery codes.
	VerifyTwoFactor(ctx context.Context, userID string, code string) (recoveryCodes []string, err error)

	// DisableTwoFactor removes userID's own Two-Factor Credential entirely.
	// Needs proof.Code while two-factor is on: ErrInvalidCode or
	// *ErrTooManyAttempts otherwise.
	DisableTwoFactor(ctx context.Context, userID string, proof TwoFactorProof) error

	// RegenerateRecoveryCodes replaces userID's existing recovery codes
	// with a fresh set, invalidating the old ones. Needs proof.Code:
	// ErrInvalidCode or *ErrTooManyAttempts otherwise.
	RegenerateRecoveryCodes(ctx context.Context, userID string, proof TwoFactorProof) (recoveryCodes []string, err error)

	// AdminDisableTwoFactor is an administrator-only recovery action:
	// adminUserID disables targetUserID's two-factor
	// authentication. Returns ErrNotAdministrator if adminUserID doesn't
	// have the administrator role. Records a Recovery Action
	// Record on success.
	AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error

	// ListRecoveryActions returns the audit trail, restricted to
	// administrators (ErrNotAdministrator otherwise).
	ListRecoveryActions(ctx context.Context, adminUserID string) ([]RecoveryActionRecord, error)

	// RequireAdministrator returns ErrNotAdministrator unless userID has the
	// administrator role now, read from the store rather than the token.
	RequireAdministrator(ctx context.Context, userID string) error

	// TestSystemMail sends a short test message through mailer to the
	// administrator adminID at their own sign-in address, in their
	// language, so a sender can be tried before it is kept. The mailer's
	// error is returned as it is. ErrNotAdministrator unless adminID is one.
	TestSystemMail(ctx context.Context, adminID string, mailer SystemMailer) error

	// ListUsers returns everyone with an Eigenpost sign-in, administrators
	// first, then by address; ErrNotAdministrator unless adminUserID is one.
	ListUsers(ctx context.Context, adminUserID string) ([]UserSummary, error)

	// SetAdministrator gives targetUserID the administrator role or takes it
	// away, and returns the target. ErrNotAdministrator unless adminUserID is
	// one; ErrLastAdministrator when it would leave none; an unknown target
	// wraps ErrUserNotFound.
	SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (User, error)

	// LastAdministratorMailbox reports whether address is adminUserID's own
	// sign-in address while they are the only administrator: deleting that
	// mailbox would leave nobody able to sign in to the dashboard.
	LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error)

	// MintAccessToken mints a fresh, short-lived (AccessTokenTTL) bearer
	// access token embedding user's identity/administrator role -- the
	// two-tier auth design's second tier (access_token.go). Called by Login/
	// CompleteTwoFactorLogin on every successful login, and by
	// GET /api/v1/auth/session on every call (its "silent refresh" dual
	// role, docs/api/accounts.md#session). Does no I/O, but still respects ctx
	// cancellation like every other Service method, for interface
	// consistency.
	MintAccessToken(ctx context.Context, user User) (token string, expiresAt time.Time, err error)

	// PasswordChangeSupported reports whether the person's mail server has a way
	// to change passwords.
	PasswordChangeSupported(ctx context.Context, userID string) (bool, error)

	// PasswordChangedAt returns when the password last changed through Eigenpost, nil for no record.
	PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error)

	// HasPassword reports whether the User has an Eigenpost password: false
	// when their primary account signs in through Google or Microsoft.
	// Changing, resetting and recovering a password are then ErrNoPassword.
	HasPassword(ctx context.Context, userID string) (bool, error)

	// ProviderSignIn signs a person in through Google or Microsoft, as
	// Login does with a password: the sign-in limit, the address's own
	// webmail (*ErrWrongAddress), the access rules, then an IMAP sign-in
	// with the access token proves the mailbox before anything is stored.
	// The first time it creates the User with a provider primary account; a
	// User of this provider gets the new grant when one came, and
	// ErrProviderGrantNeeded when none did and the stored one doesn't work.
	// Every refusal is ErrInvalidCredentials, whether or not a User exists.
	ProviderSignIn(ctx context.Context, p ProviderLogin) (LoginResult, error)

	// AddProviderAccount adds a provider account to userID after the
	// access rules (ErrAccountNotAllowed or *ErrExternalAccountOff), a check that they don't
	// have the address already (ErrAccountExists) and the IMAP proof.
	AddProviderAccount(ctx context.Context, userID string, p ProviderLogin) (AccountSummary, error)

	// RenewProviderAccount stores a new grant for accountID, a provider
	// account of the same kind, or with switching moves a password account
	// at the provider's server to provider sign-in, deleting its stored
	// passwords. The sign-in must be for the account's address
	// (ErrAccountMismatch otherwise) and is proved over IMAP first.
	RenewProviderAccount(ctx context.Context, userID, accountID string, p ProviderLogin, switching bool) (AccountSummary, error)

	// ChangePassword changes the person's mail password, given a grant, with
	// their own credentials, then updates the stored copy, ends every session but
	// keepSession and revokes every assistant connection. It returns ErrInvalidCredentials, *ErrTooManyAttempts,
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
	// VerifyPasskeyOptions starts verifying action with a passkey the mail
	// server keeps, for the page at origin: the WebAuthn request options. The
	// assertion then goes to Verify with MethodPasskey. ErrNoPasskey without
	// one.
	VerifyPasskeyOptions(ctx context.Context, userID string, action VerifyAction, origin string) (json.RawMessage, error)
	// WithGrant runs do once token is a waiting grant of this person for
	// action, else answers ErrVerificationRequired. The grant is used up only
	// when do succeeds: a change the server refuses leaves it usable.
	WithGrant(ctx context.Context, userID, token string, action VerifyAction, do func(ctx context.Context) error) error

	// RecoveryAddress returns the person's recovery address, confirmed and
	// waiting, masked. ErrSystemMailOff when Eigenpost can't send mail.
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
	// session, revokes every assistant connection and mails the mailbox a notice. ErrLinkInvalid,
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
	// BeginHandoff makes the token of a link that signs userID in on another
	// of the server's hosts. It works once, within HandoffLifetime.
	BeginHandoff(ctx context.Context, userID string) (string, error)
	// RedeemHandoff uses a handoff token and signs its person in as Login
	// does, with no second factor asked when they had passed it. An unknown,
	// used or expired token is ErrLinkInvalid, as is one whose person turned
	// two-factor on since; refusals count against clientIP as failed
	// sign-ins do, and past that limit it is *ErrTooManyAttempts.
	RedeemHandoff(ctx context.Context, token string, clientIP netip.Addr) (LoginResult, error)

	// AcceptInvitation creates the mailbox with the person's password, signs
	// them in, and confirms their recovery address. The link stays usable until
	// that all worked. ErrLinkInvalid, ErrAddressTaken, *mailadmin.ErrRejected,
	// ErrMailAdminKeyTooPowerful, the errors of Login, or the mail server's.
	AcceptInvitation(ctx context.Context, token, password string, clientIP netip.Addr) (LoginResult, error)

	// SendSetPasswordLink mails sendTo a link to choose the password of
	// mailbox on the bundled server, replacing the mailbox's open one. Only an
	// administrator may (ErrNotAdministrator); ErrSystemMailOff without system
	// mail or a bundled server for the mailbox; ErrInvalidAddress for a
	// malformed sendTo or the mailbox itself. The caller checks that the
	// mailbox exists, isn't a system mailbox, and that sendTo isn't another of
	// its addresses.
	SendSetPasswordLink(ctx context.Context, adminUserID, mailbox, sendTo string) error
	// SetPasswordLinksAvailable reports whether a set-password link could be
	// sent for mailbox: there is system mail, and the mailbox's domain is on
	// the bundled server. Whether the mailbox is a system one is the caller's.
	SetPasswordLinksAvailable(mailbox string) bool
	// SetPasswordLinkAddress returns the mailbox a set-password link is for,
	// without using the link: ErrLinkInvalid, or *ErrTooManyAttempts past the
	// per-client sign-in limit, which counts every request.
	SetPasswordLinkAddress(ctx context.Context, token string, clientIP netip.Addr) (string, error)
	// SetPasswordFromLink sets the mailbox's password from a set-password
	// link, then ends the sessions and assistant connections of everyone
	// holding it. It never signs anyone in and keeps no copy of the password.
	// ErrLinkInvalid, *mailadmin.ErrRejected, *mailadmin.ErrUnavailable (the
	// link stays valid), or *ErrTooManyAttempts as SetPasswordLinkAddress.
	SetPasswordFromLink(ctx context.Context, req SetPassword) error
}

// imapConnectFunc abstracts internal/imap.Session.Connect for test
// injection: Login/AddAccount/
// UpdateCredentials MUST go through this seam rather than a second,
// hand-rolled credential-checking path, but unit tests should not need a
// real IMAP server to exercise the branching logic around it.
type imapConnectFunc func(ctx context.Context, cfg imap.SessionConfig) error

// defaultIMAPConnect is the production imapConnectFunc: a one-shot
// connect-and-login-then-close through internal/imap's own Session.Connect.
// It never keeps the connection open -- Login only needs to
// know whether the credentials are valid, not to serve subsequent IMAP
// traffic (that is cmd/server/main.go's per-request resolver's job).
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

// service is the concrete Service implementation.
type service struct {
	store Store
	// keys seals and opens the stored secrets; tokens signs access tokens.
	keys   *secrets.Keyring
	tokens *TokenSigner

	// sessionDuration is how long a newly-issued Session remains valid.
	sessionDuration time.Duration

	// now is a seam for tests; production callers get the real clock.
	now func() time.Time

	// connectIMAP/connectSMTP/connectSieve are seams for tests;
	// production callers get defaultIMAPConnect/defaultSMTPConnect/
	// defaultSieveConnect.
	connectIMAP  imapConnectFunc
	connectSMTP  smtpConnectFunc
	connectSieve sieveConnectFunc

	// activity holds session activity writes to one a minute per session.
	activity sessionActivity

	// pendingMu/pending back Login's two-factor-required branch and
	// CompleteTwoFactorLogin's consumption of it. See
	// pendingLogin's doc comment for why this is in-memory, not persisted.
	pendingMu sync.Mutex
	pending   map[string]pendingLogin

	// closer, if set, closes kept-open mail-server connections when
	// credentials change, an account is removed or a user logs out
	// so nothing keeps using the old credentials. nil means there is nothing to close.
	closer ConnectionCloser

	// resolver finds the servers for a sign-in address. nil
	// finds none, so only Users with a recorded address can sign in.
	resolver ServerResolver

	// dialFor picks the dialer for each mail-server connection. nil dials
	// every host directly.
	dialFor DialPolicy

	// access decides who may sign in and which mailboxes may be added; nil
	// allows everyone.
	access Access

	// signInLimit/twoFactorLimit slow repeated failures.
	// nil limits nothing.
	findMailAdmin MailAdminFinder
	// findBundled returns the bundled server for the domains it serves, and
	// bundledIMAPHost marks the accounts on it; both empty without one.
	findBundled BundledFinder
	// bootstrapAdmin is the address made an administrator when it signs in, "" for none.
	bootstrapAdmin  string
	bundledIMAPHost string
	// bundledSieve is whether the bundled server offers ManageSieve.
	bundledSieve bool
	// identity is the bundled server's identity service; nil keeps the
	// stored passwords of the mailboxes on it.
	identity IdentityService
	// factorRequired reports whether an address's domain on the bundled
	// server requires a second factor; nil says none does.
	factorRequired func(ctx context.Context, address string) (bool, error)
	signInAt       SignInAtFinder
	signInAlso     SignInAlsoFinder
	// mailer sends Eigenpost's own mail; webmailFor gives its links' address.
	mailer     SystemMailer
	webmailFor WebmailFinder
	// brandLanguage gives an address's brand language for system mail; nil means none.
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

	// sieve fills in missing Sieve settings at sign-in and add-account.
	// nil finds none.
	sieve *SieveFinder
}

// WithSieveFinder makes sign-in and add-account fill in an account's
// missing Sieve settings.
func WithSieveFinder(f *SieveFinder) ServiceOption {
	return func(s *service) { s.sieve = f }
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
// IP; an unknown IP has no key. A "+tag" is left out of the address: mail
// servers deliver local+tag@domain to local@domain's mailbox and accept it as
// that mailbox's login, so with the tag every new tag would start a fresh count.
func addressKey(addr string) string {
	if local, domain, ok := strings.Cut(addr, "@"); ok {
		if base, _, tagged := strings.Cut(local, "+"); tagged && base != "" {
			addr = base + "@" + domain
		}
	}
	return "address:" + addr
}

// ClientKey is the key a failure limit counts a client under: its address,
// or its /64 for IPv6.
func ClientKey(ip netip.Addr) string { return ipKey(ip) }

func ipKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	ip = ip.Unmap()
	// One IPv6 client usually holds a whole /64, so the /64 is the client
	// (otherwise one client could rotate through its addresses); IPv4 stays per address.
	if ip.Is6() {
		if p, err := ip.WithZone("").Prefix(64); err == nil {
			return "ip:" + p.String()
		}
	}
	return "ip:" + ip.String()
}

// Access decides who may sign in and which mailboxes may be added, by one
// set of rules. *access.Evaluator implements it; besides memory it may ask
// DNS for an address's MX, only when that could decide.
type Access interface {
	// SignIn reports whether address (or a legacy IMAP username) may sign
	// in. service is the outside service the address was proven at by its
	// sign-in page, "" when not known.
	SignIn(ctx context.Context, address, service string) bool
	// StillSignedIn reports whether someone already signed in with address
	// may stay: a failed lookup never signs anyone out.
	StillSignedIn(ctx context.Context, address string) bool
	// SignInUndecided reports whether SignIn refuses address only because
	// what would decide isn't known yet, such as the bundled server's
	// domains before they are first read.
	SignInUndecided(ctx context.Context, address, service string) bool
	// MayAdd reports whether mailbox may be added as another account by
	// someone signed in with adder; when it may not and an outside
	// service's rule decided, refusedBy names it.
	MayAdd(ctx context.Context, adder, mailbox, service string) (ok bool, refusedBy string)
}

// WithAccess sets the rules Login, CompleteTwoFactorLogin, CurrentUser,
// AddAccount and AddAccountByAddress check. Mailboxes already added are not
// checked again.
func WithAccess(a Access) ServiceOption {
	return func(s *service) { s.access = a }
}

// signInAllowed reports whether the rules let subject (an address, or a
// legacy User's IMAP username) sign in. service is as for Access.SignIn.
func (s *service) signInAllowed(ctx context.Context, subject, service string) bool {
	return s.access == nil || s.access.SignIn(ctx, subject, service)
}

// errRulesUndecided is why a sign-in the rules can't decide yet is answered
// as the mail server not answering: it isn't the person's password.
var errRulesUndecided = fmt.Errorf("the bundled server's domains aren't known yet")

// signInUndecided is the error for a sign-in of subject the rules refused
// only because they can't decide yet, nil when they truly refused it.
// service is as for Access.SignIn.
func (s *service) signInUndecided(ctx context.Context, subject, service string) error {
	if s.access == nil || !s.access.SignInUndecided(ctx, subject, service) {
		return nil
	}
	return &imap.ErrUnavailable{Err: errRulesUndecided}
}

// stillSignedIn reports whether the rules let a User already signed in with
// subject stay.
func (s *service) stillSignedIn(ctx context.Context, subject string) bool {
	return s.access == nil || s.access.StillSignedIn(ctx, subject)
}

// addRefused is the error for userID adding mailbox when the rules, or
// their domain's own add list, refuse it, nil when they don't:
// *ErrExternalAccountOff when an outside service's rule decided, else
// ErrAccountNotAllowed. service is as for Access.SignIn.
func (s *service) addRefused(ctx context.Context, userID, mailbox, service string) error {
	if s.access == nil {
		return nil
	}
	// Who adds matters: their domain may have a list of its own.
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: add account: %w", err)
	}
	ok, by := s.access.MayAdd(ctx, user.SignInSubject(), mailbox, service)
	switch {
	case ok:
		return nil
	case by != "":
		slog.Default().InfoContext(ctx, "auth: add account refused: the service is turned off for adding", "service", by, "domain", domainOf(mailbox))
		return &ErrExternalAccountOff{Service: by}
	}
	slog.Default().InfoContext(ctx, "auth: add account refused: the rules do not allow the mailbox", "domain", domainOf(mailbox))
	return ErrAccountNotAllowed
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
// refuses private addresses (every other host, so a sign-in can't make
// Eigenpost dial into its own network).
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

// ConnectionCloser closes kept-open mail-server connections (the IMAP pool)
// for one account or for every account of one user. Both must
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
