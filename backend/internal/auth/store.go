// See doc.go for this package's package-level overview.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// User is one distinct logged-in identity.
type User struct {
	ID               string
	PrimaryAccountID string
	IsAdministrator  bool
	CreatedAt        time.Time

	// SignInAddress is the lower-cased address this User signs in with,
	// or nil for a User created before sign-in by address
	// who hasn't signed in since. Unique among Users when set.
	SignInAddress *string

	// PrimaryIMAPUsername is the IMAP username of the primary Mail Account,
	// loaded with the User so the sign-in lists can be checked for a User
	// without a SignInAddress without a second
	// query. Empty if the User has no primary account.
	PrimaryIMAPUsername string

	// TwoFactorEnabled is a computed, not-persisted convenience field: true
	// when this User has an active (not merely pending) Two-Factor
	// Credential. It is populated by Service.CurrentUser (and left false by
	// Store methods, which have no notion of it) so the
	// GET /api/v1/auth/session response can report it without a second
	// round trip at the handler layer.
	TwoFactorEnabled bool

	// SecondFactorSetup is computed, not stored: the User's primary mailbox
	// is on the bundled server, its domain requires a second factor and it
	// has none yet. Until it has, the User reaches only the factor routes.
	SecondFactorSetup bool
}

// UserSummary is one person in the administrators' list.
type UserSummary struct {
	ID string
	// Address is the sign-in address, else the primary account's login.
	Address         string
	IsAdministrator bool
	TwoFactor       bool
	CreatedAt       time.Time
}

// SignInSubject is what the sign-in lists are checked against for this
// User: the sign-in address, or for a User without
// one the primary IMAP username, which may not be an address.
func (u User) SignInSubject() string {
	if u.SignInAddress != nil {
		return *u.SignInAddress
	}
	return u.PrimaryIMAPUsername
}

// MailAccount is one configured IMAP/SMTP/Sieve connection profile.
// A provider account (SignInKind google or microsoft) has no password for
// any protocol and no Sieve settings: it holds the provider's sealed grant
// instead, and its IMAPSecretEncrypted is empty. An eigenpost account (a
// mailbox on the bundled server signed in with tokens) has no password
// either: it holds its identity session's sealed refresh token.
// Secret fields are always the encrypted
// form -- Store implementations never decrypt on the caller's behalf;
// encryption/decryption is Service's/crypto.go's responsibility, never
// Store's, so a Store implementation can never accidentally leak plaintext.
type MailAccount struct {
	ID          string
	OwnerUserID string
	IsPrimary   bool

	IMAPHost            string
	IMAPPort            int
	IMAPTLSMode         imap.TLSMode
	IMAPUsername        string
	IMAPSecretEncrypted []byte

	SMTPHost            *string
	SMTPPort            *int
	SMTPTLSMode         *imap.TLSMode
	SMTPUsername        *string
	SMTPSecretEncrypted []byte

	SieveHost            *string
	SievePort            *int
	SieveTLSMode         *imap.TLSMode
	SieveUsername        *string
	SieveSecretEncrypted []byte

	// SignInKind is how the account signs in to its mail server: one of the
	// SignIn* constants. Empty when writing means SignInPassword.
	SignInKind string
	// ProviderGrantEncrypted is a provider account's refresh token, sealed
	// like the passwords (ProviderGrantColumn); nil for a password account.
	ProviderGrantEncrypted []byte
	// ProviderGrantRenewedAt is when the grant last gave an access token,
	// nil before the first renewal.
	ProviderGrantRenewedAt *time.Time
	// ProviderScopes are the scopes the grant holds, space-separated; "" for
	// a grant stored before they were kept, which holds mail access only.
	ProviderScopes string

	// IdentityRefreshEncrypted is an eigenpost account's refresh token at
	// the bundled server's identity service, sealed like the passwords
	// (IdentityRefreshColumn); nil for any other account.
	IdentityRefreshEncrypted []byte
	// IdentitySessionID names that session, to end it; "" for any other
	// account.
	IdentitySessionID string

	// CredentialStatus is "ok" or "needs_update". Use the CredentialStatus* constants
	// below rather than string literals.
	CredentialStatus string

	// NewSignatureID and ReplySignatureID are the account's default
	// signatures for new messages and for replies/forwards,
	// nil for none.
	NewSignatureID   *string
	ReplySignatureID *string

	CreatedAt time.Time
	UpdatedAt time.Time
}

// CredentialStatus values for MailAccount.CredentialStatus: "needs_update"
// once the server refuses the stored password, "ok" once one works.
const (
	CredentialStatusOK          = "ok"
	CredentialStatusNeedsUpdate = "needs_update"
)

// SignInKind values for MailAccount.SignInKind.
const (
	SignInPassword = "password"
	// SignInEigenpost is a mailbox on the bundled server signed in with
	// tokens from its identity service. It answers every route as a
	// password account does.
	SignInEigenpost = "eigenpost"
	SignInGoogle    = "google"
	SignInMicrosoft = "microsoft"
)

// IsProvider reports whether the account signs in through Google or
// Microsoft rather than at its own mail server.
func (a MailAccount) IsProvider() bool {
	return a.SignInKind == SignInGoogle || a.SignInKind == SignInMicrosoft
}

// SignsInWithTokens reports whether the account holds an identity session
// instead of a password.
func (a MailAccount) SignsInWithTokens() bool {
	return a.SignInKind == SignInEigenpost
}

// TwoFactorCredential is present only while a User has two-factor
// authentication enabled. Exactly
// one of TOTPSecretEncrypted/PendingSecretEncrypted is expected to be
// non-nil at a time per the entity's Pending/Active state machine, though
// the type itself does not enforce that -- Service is responsible for the
// transitions.
type TwoFactorCredential struct {
	UserID                 string
	TOTPSecretEncrypted    []byte // non-nil once Active
	PendingSecretEncrypted []byte // non-nil while enrollment is Pending
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

// RecoveryCode is one single-use recovery code's salted hash, stored as a
// child-table row of the Two-Factor Credential.
type RecoveryCode struct {
	ID        string
	UserID    string
	CodeHash  []byte
	Consumed  bool
	CreatedAt time.Time
}

// Session is a bounded-lifetime authenticated login session.
type Session struct {
	Token     string
	UserID    string
	CreatedAt time.Time
	ExpiresAt time.Time
	// ID names the session in lists and to end it; it is random, never
	// derived from the token.
	ID string
	// LastActiveAt and LastAddress start at sign-in and then follow the
	// session's requests; UserAgent is the one it signed in with. The
	// store sets LastActiveAt when creating.
	LastActiveAt time.Time
	LastAddress  string
	UserAgent    string
}

// LiveSession is one session as the list of what is signed in now shows it.
type LiveSession struct {
	ID           string
	UserAgent    string
	LastAddress  string
	LastActiveAt time.Time
	CreatedAt    time.Time
	// Current marks the session the list was asked from.
	Current bool
}

// RecoveryActionRecord is a write-only audit entry for an administrator's
// recovery action on another User's account.
type RecoveryActionRecord struct {
	ID                  string
	AdministratorUserID string
	AffectedUserID      string
	Action              string
	CreatedAt           time.Time
}

// TrustedSender is one sender whose mail a User shows with remote content
// loaded. Address is lower-cased; a User has each
// address at most once.
type TrustedSender struct {
	Address   string
	CreatedAt time.Time
}

// Signature is one of a User's named signatures. HTML is
// stored as sent; pictures are data: URLs inside it.
type Signature struct {
	ID        string
	Name      string
	HTML      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// RecoveryAction values for RecoveryActionRecord.Action.
const (
	RecoveryActionDisableTwoFactor = "disable_two_factor"
)

// Store is the persistence boundary Service depends on.
// Every method that concerns a specific User's data takes that User's ID as
// an explicit parameter and MUST scope its underlying query by it
// -- there is deliberately no unscoped "list all" method
// anywhere on this interface.
//
// Two concrete implementations exist: postgres_store.go (the real,
// pgx-backed implementation) and fake_store_test.go (an in-memory fake used
// by this package's unit tests, mirroring the fake-server precedent from
// internal/imap/internal/smtp/internal/sieve).
type Store interface {
	// CreateUserWithPrimaryAccount atomically creates a new User row and
	// its primary Mail Account row (so no User exists without one),
	// returning both with their generated IDs and
	// User.PrimaryAccountID set.
	CreateUserWithPrimaryAccount(ctx context.Context, account MailAccount) (User, MailAccount, error)

	// CreateSignedInUser is CreateUserWithPrimaryAccount for a first
	// sign-in: the User's sign-in address is recorded in the same
	// transaction, so two first sign-ins for one address leave one User
	// When another User already holds the address it creates
	// nothing and returns an error wrapping ErrSignInAddressTaken.
	CreateSignedInUser(ctx context.Context, account MailAccount, address string) (User, MailAccount, error)

	// GetUserByID returns the User identified by id.
	GetUserByID(ctx context.Context, id string) (User, error)

	// FindUserByPrimaryIMAP looks up the User (if any) whose primary Mail
	// Account matches (imapHost, imapUsername) -- the login-time lookup
	// key. No match returns an error wrapping
	// ErrUserNotFound. This is the one place a query spans across
	// Users rather than being scoped to a single owner, by necessity: at
	// login time the caller does not yet know which User (if any) they
	// are.
	FindUserByPrimaryIMAP(ctx context.Context, imapHost, imapUsername string) (User, error)

	// FindUserBySignInAddress returns the User whose SignInAddress equals
	// address. The caller passes the address
	// already normalised (lower-cased); the match is exact. Like
	// FindUserByPrimaryIMAP it spans Users, because at login the caller
	// doesn't yet know who they are. No match returns an error wrapping
	// ErrUserNotFound.
	FindUserBySignInAddress(ctx context.Context, address string) (User, error)

	// SetSignInAddress records address (already lower-cased by the caller)
	// as userID's SignInAddress. Setting the address the User already has
	// is a no-op. If another User already has it, the error wraps
	// ErrSignInAddressTaken and nothing changes; an unknown userID returns
	// an error wrapping ErrUserNotFound.
	SetSignInAddress(ctx context.Context, userID string, address string) error

	// ListMailAccounts returns every Mail Account owned by ownerUserID,
	// scoped by owner in the query.
	ListMailAccounts(ctx context.Context, ownerUserID string) ([]MailAccount, error)

	// GetMailAccount returns the Mail Account identified by id, scoped to
	// ownerUserID. An account that doesn't exist or isn't ownerUserID's is
	// an error wrapping ErrMailAccountNotFound, the same for both so its
	// existence never leaks.
	GetMailAccount(ctx context.Context, ownerUserID string, accountID string) (MailAccount, error)

	// InsertMailAccount creates a new, non-primary Mail Account row.
	InsertMailAccount(ctx context.Context, account MailAccount) (MailAccount, error)

	// DeleteMailAccount deletes the (non-primary) Mail Account identified
	// by accountID, scoped to ownerUserID.
	DeleteMailAccount(ctx context.Context, ownerUserID string, accountID string) error

	// UpdateMailAccountCredentials replaces the stored, encrypted
	// connection secret(s) for accountID (scoped to ownerUserID) and sets
	// its CredentialStatus. A nil SMTPSecretEncrypted or
	// SieveSecretEncrypted keeps the stored secret for that protocol, so an
	// update that leaves a protocol out doesn't wipe it. Only the secrets
	// and CredentialStatus are written; host, port,
	// TLS mode and username never change here.
	UpdateMailAccountCredentials(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error

	// UpdateMailAccountServers replaces accountID's (scoped to ownerUserID)
	// connection settings at sign-in, when the operator's settings for the
	// domain have changed: the
	// IMAP host, port, TLS mode and username are always written; the SMTP
	// host, port, TLS mode, username and secret are written when
	// account.SMTPHost is set (all five must then be set) and kept
	// otherwise. The IMAP secret, Sieve settings and CredentialStatus never
	// change here.
	UpdateMailAccountServers(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error

	// SetMailAccountSignatureDefaults sets accountID's (scoped to
	// ownerUserID) default signatures; nil is none. The ids must
	// be ownerUserID's signatures (the caller checks; an id that isn't is
	// ErrSignatureNotFound). An account the user doesn't own is
	// ErrMailAccountNotFound.
	SetMailAccountSignatureDefaults(ctx context.Context, ownerUserID string, accountID string, newID *string, replyID *string) error

	// ListSignatures returns userID's signatures, oldest first.
	ListSignatures(ctx context.Context, userID string) ([]Signature, error)

	// CreateSignature adds a signature for userID unless they already have
	// max (ErrTooManySignatures).
	CreateSignature(ctx context.Context, userID string, name string, html string, max int) (Signature, error)

	// UpdateSignature replaces the name and HTML of userID's signature id;
	// one that isn't userID's is ErrSignatureNotFound.
	UpdateSignature(ctx context.Context, userID string, id string, name string, html string) (Signature, error)

	// DeleteSignature removes userID's signature id; accounts using it fall
	// back to none. One that isn't userID's is ErrSignatureNotFound.
	DeleteSignature(ctx context.Context, userID string, id string) error

	// SetMailAccountCredentialStatus updates only CredentialStatus for
	// accountID, scoped to ownerUserID (used when a live connect attempt
	// against a stored secret succeeds or fails, independent of an
	// explicit credential-update call).
	SetMailAccountCredentialStatus(ctx context.Context, ownerUserID string, accountID string, status string) error

	// SetProviderGrant stores accountID's (scoped to ownerUserID) sealed
	// grant and when it was renewed, after the provider handed out a new
	// refresh token. Only a provider account has one: for a password
	// account, or one that isn't ownerUserID's, it is an error wrapping
	// ErrMailAccountNotFound and nothing changes.
	SetProviderGrant(ctx context.Context, ownerUserID string, accountID string, grant []byte, renewedAt time.Time) error

	// SwitchMailAccountToProvider moves accountID's (scoped to ownerUserID)
	// password account to provider sign-in in one write: account's sign-in
	// kind, sealed grant, IMAP and SMTP settings; every stored password and
	// the Sieve settings are removed; the status is ok. An account that
	// already signs in through a provider, or isn't ownerUserID's, is an
	// error wrapping ErrMailAccountNotFound and nothing changes.
	SwitchMailAccountToProvider(ctx context.Context, ownerUserID string, accountID string, account MailAccount, renewedAt time.Time) error

	// SetProviderScopes records the scopes accountID's (scoped to
	// ownerUserID) grant holds, after a sign-in replaced it. Only a provider
	// account has them; otherwise it is an error wrapping
	// ErrMailAccountNotFound.
	SetProviderScopes(ctx context.Context, ownerUserID string, accountID string, scopes string) error

	// SetProviderGrantRenewedAt records when accountID's grant last gave an
	// access token, when the refresh token itself didn't change.
	SetProviderGrantRenewedAt(ctx context.Context, ownerUserID string, accountID string, renewedAt time.Time) error

	// SwitchMailAccountToIdentity makes accountID (scoped to ownerUserID),
	// a password or eigenpost account, an eigenpost account holding the
	// session sessionID with its sealed refresh token, deleting its stored
	// passwords and setting its status ok. With ifPassword set, only a
	// password account whose stored IMAP password is still those sealed
	// bytes is changed. When nothing matches it returns an error wrapping
	// ErrMailAccountNotFound and nothing changes.
	SwitchMailAccountToIdentity(ctx context.Context, ownerUserID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error

	// RotateIdentityRefresh stores the eigenpost account's new sealed
	// refresh token for the session sessionID. When the account holds
	// another session now it returns an error wrapping
	// ErrMailAccountNotFound and nothing changes.
	RotateIdentityRefresh(ctx context.Context, ownerUserID, accountID, sessionID string, refresh []byte) error

	// SwitchMailAccountToPassword makes the eigenpost account accountID a
	// password account again with account's sealed IMAP and (when set) SMTP
	// passwords, for when the identity service is no longer configured. Its
	// status becomes ok. When it isn't an eigenpost account it returns an
	// error wrapping ErrMailAccountNotFound and nothing changes.
	SwitchMailAccountToPassword(ctx context.Context, ownerUserID, accountID string, account MailAccount) error

	// GetTwoFactorCredential returns userID's Two-Factor Credential, if
	// any.
	GetTwoFactorCredential(ctx context.Context, userID string) (TwoFactorCredential, bool, error)

	// UpsertTwoFactorCredential creates or replaces userID's Two-Factor
	// Credential row.
	UpsertTwoFactorCredential(ctx context.Context, cred TwoFactorCredential) error

	// DeleteTwoFactorCredential removes userID's Two-Factor Credential
	// entirely, along with its recovery codes (Active -> no row).
	DeleteTwoFactorCredential(ctx context.Context, userID string) error

	// ReplaceRecoveryCodes atomically replaces userID's existing recovery
	// codes with codes, invalidating the old ones.
	ReplaceRecoveryCodes(ctx context.Context, userID string, codes []RecoveryCode) error

	// ListRecoveryCodes returns userID's current recovery codes (consumed
	// and unconsumed alike, so the caller can check/mark single-use
	// consumption).
	ListRecoveryCodes(ctx context.Context, userID string) ([]RecoveryCode, error)

	// ConsumeRecoveryCode marks the recovery code identified by id
	// (scoped to userID) as consumed. Returns an error if it was already
	// consumed (single-use enforcement).
	ConsumeRecoveryCode(ctx context.Context, userID string, id string) error

	// CreateSession creates a new Session row.
	CreateSession(ctx context.Context, session Session) error

	// GetSession returns the Session identified by token, or an error if
	// no such row exists.
	GetSession(ctx context.Context, token string) (Session, error)

	// DeleteSession deletes the Session identified by token (idempotent --
	// deleting an already-absent token is not an error).
	DeleteSession(ctx context.Context, token string) error

	// DeleteSessionsForUser deletes every Session belonging to userID
	// (used by AdminDisableTwoFactor's session-invalidation step).
	DeleteSessionsForUser(ctx context.Context, userID string) error

	// DeleteOtherSessions deletes all of a user's sessions except the one with
	// token keep and returns how many it deleted.
	DeleteOtherSessions(ctx context.Context, userID, keep string) (int, error)

	// ListSessions returns userID's sessions still valid at now, newest
	// activity first. The one with token currentSession has Current set; an
	// empty currentSession marks none.
	ListSessions(ctx context.Context, userID, currentSession string, now time.Time) ([]LiveSession, error)

	// DeleteSessionByID deletes userID's session id if it is still valid at
	// now, and reports whether there was one.
	DeleteSessionByID(ctx context.Context, userID, id string, now time.Time) (bool, error)

	// TouchSession records a request of userID's session token at at, from
	// address, unless its last activity is after notBefore.
	TouchSession(ctx context.Context, userID, token string, at time.Time, address string, notBefore time.Time) error

	// RecordSignIn keeps one sign-in of a User. A raw session token in it is
	// kept only as its hash.
	RecordSignIn(ctx context.Context, signIn SignIn) error

	// ListSignIns returns userID's sign-ins since since, newest first, at most
	// limit. The one whose session is currentSession has Current set; an
	// empty currentSession marks none.
	ListSignIns(ctx context.Context, userID, currentSession string, since time.Time, limit int) ([]SignIn, error)

	// PruneSignIns deletes every User's sign-ins from before cutoff and
	// returns how many.
	PruneSignIns(ctx context.Context, cutoff time.Time) (int64, error)

	// CreateHandoff keeps a handoff link under tokenHash, the token itself
	// never reaching the store, and deletes those expired before now.
	CreateHandoff(ctx context.Context, tokenHash string, handoff Handoff, now time.Time) error
	// UseHandoff deletes the handoff kept under tokenHash and returns it, so
	// it works once; ErrLinkInvalid when there is none. Whether it expired is
	// the caller's to check.
	UseHandoff(ctx context.Context, tokenHash string) (Handoff, error)

	// RevokeAllAssistantConnections revokes every assistant connection of
	// userID not already revoked, as a password change ends every session.
	RevokeAllAssistantConnections(ctx context.Context, userID string, at time.Time) error

	// UsersHoldingMailbox returns the users with a mail account signing in as
	// username at imapHost, compared without case and a trailing dot: whoever
	// keeps that mailbox's password, as their own mailbox or an added one.
	UsersHoldingMailbox(ctx context.Context, imapHost, username string) ([]string, error)

	// PasswordChangedAt returns when the password last changed through Eigenpost, nil for no record.
	PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error)
	// SetPasswordChangedAt records that time.
	SetPasswordChangedAt(ctx context.Context, userID string, at time.Time) error

	// GetRecoveryAddress returns the user's confirmed recovery address, or false.
	GetRecoveryAddress(ctx context.Context, userID string) (string, bool, error)
	// SetRecoveryAddress makes address the user's confirmed recovery address.
	SetRecoveryAddress(ctx context.Context, userID, address string) error

	// CreateAccountLink stores link under token, which is kept only as a hash.
	// It deletes the unused links of the same kind for the same user (or, for
	// one without a user, the same address), so only the newest works, and links
	// used or expired more than 30 days ago.
	CreateAccountLink(ctx context.Context, token string, link AccountLink) (AccountLink, error)
	// FindAccountLink returns the unused, unexpired link of kind with token,
	// without using it; ErrLinkInvalid otherwise.
	FindAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error)
	// UseAccountLink is FindAccountLink that also marks the link used, at most
	// once however many callers race for it.
	UseAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error)
	// ListAccountLinks returns every link of kind, newest first.
	ListAccountLinks(ctx context.Context, kind LinkKind) ([]AccountLink, error)
	// GetAccountLink returns the link of kind with id; ErrLinkInvalid if none.
	GetAccountLink(ctx context.Context, id string, kind LinkKind) (AccountLink, error)
	// DeleteAccountLink deletes the link of kind with id; ErrLinkInvalid if none.
	DeleteAccountLink(ctx context.Context, id string, kind LinkKind) error
	// PendingRecoveryAddress returns the address of the user's unused, unexpired
	// recovery confirmation link, or false.
	PendingRecoveryAddress(ctx context.Context, userID string, now time.Time) (string, bool, error)
	// CancelPendingRecoveryAddress deletes the user's unused recovery-address
	// confirmation links, so none of them changes the address any more.
	CancelPendingRecoveryAddress(ctx context.Context, userID string) error

	// InsertRecoveryActionRecord appends a new audit entry (write-only, no
	// update/delete path).
	InsertRecoveryActionRecord(ctx context.Context, record RecoveryActionRecord) (RecoveryActionRecord, error)

	// ListRecoveryActionRecords returns the full audit trail (restricted
	// to administrators at the Service layer, not here --
	// Store itself has no notion of "who is calling").
	ListRecoveryActionRecords(ctx context.Context) ([]RecoveryActionRecord, error)

	// PromoteAdministratorByAddress sets IsAdministrator = true for the User
	// who signs in with exactly this normalised address; sign-in addresses are
	// unique, and a login name isn't (two domains can both have an "alice").
	// It is cmd/server/main.go's EIGENPOST_BOOTSTRAP_ADMIN_EMAIL startup mechanism,
	// deliberately absent from Service's interface so no HTTP-reachable path can
	// grant the role. Idempotent. Returns promoted=false (no error) if nobody
	// has signed in with this address yet.
	PromoteAdministratorByAddress(ctx context.Context, address string) (promoted bool, err error)

	// CountAdministrators returns how many Users have the administrator role.
	CountAdministrators(ctx context.Context) (int, error)

	// ListUsers returns every User for the administrators' list, with
	// whether two-factor is on; Service lets only administrators call it.
	ListUsers(ctx context.Context) ([]UserSummary, error)

	// SetAdministrator gives userID the administrator role or takes it away.
	// Taking it from the last administrator is refused with
	// ErrLastAdministrator, decided in the same write, so two administrators
	// removing each other at once can't leave none. An unknown userID is an
	// error wrapping ErrUserNotFound.
	SetAdministrator(ctx context.Context, userID string, administrator bool) error

	// ListTrustedSenders returns userID's trusted senders,
	// sorted by address. A User with none gets an empty list, not an error.
	ListTrustedSenders(ctx context.Context, userID string) ([]TrustedSender, error)

	// AddTrustedSender records address (already lower-cased by the caller)
	// as trusted by userID. Adding an address userID already trusts is a
	// no-op that keeps the original CreatedAt.
	AddTrustedSender(ctx context.Context, userID string, address string) error

	// RemoveTrustedSender removes address from userID's trusted senders.
	// Removing an address that isn't there is not an error.
	RemoveTrustedSender(ctx context.Context, userID string, address string) error

	// GetPreferences returns userID's preferences document and
	// when it was last changed. A User with nothing saved gets an empty,
	// non-nil document and a nil time.
	GetPreferences(ctx context.Context, userID string) (Preferences, *time.Time, error)

	// PatchPreferences merges patch into userID's document (see
	// MergePreferences: a field replaces the stored one, null removes it)
	// and returns the result. The read, merge and write are one atomic
	// step, so concurrent patches to different fields all survive. A patch
	// MergePreferences refuses returns its *InvalidPreferenceError and
	// changes nothing. An empty patch writes nothing. An unknown userID
	// returns an error wrapping ErrUserNotFound.
	PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (Preferences, *time.Time, error)
}

// checkSMTPSettings enforces UpdateMailAccountServers' all-or-nothing SMTP
// rule, shared by every Store implementation. An account that signs in with
// tokens gives no SMTP password.
func checkSMTPSettings(a MailAccount) error {
	set := []bool{a.SMTPHost != nil, a.SMTPPort != nil, a.SMTPTLSMode != nil, a.SMTPUsername != nil}
	if !a.SignsInWithTokens() {
		set = append(set, a.SMTPSecretEncrypted != nil)
	}
	for _, s := range set[1:] {
		if s != set[0] {
			return errors.New("SMTP host, port, TLS mode, username and secret must be given together")
		}
	}
	return nil
}
