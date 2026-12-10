package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrInvalidCredentials is returned by Login/AddAccount/UpdateCredentials
// when a live connect attempt fails for a credentials reason (bad username
// or bad password) rather than an infrastructure reason. Deliberately
// generic across "bad username" and "bad password" -- callers must
// not attempt to distinguish the two from this error alone.
var ErrInvalidCredentials = fmt.Errorf("auth: invalid credentials")

// ErrTwoFactorRequired is returned by Login when the matched/created User
// has an active Two-Factor Credential: no Session is issued yet, and the
// caller must call CompleteTwoFactorLogin with the PendingLoginToken
// carried by this error (see PendingLoginToken field below).
type ErrTwoFactorRequired struct {
	// PendingLoginToken must be presented to CompleteTwoFactorLogin along
	// with a TOTP or recovery code to finish the login.
	PendingLoginToken string
	// Factors are what the person can use: "totp", "passkey", "email",
	// "recovery".
	Factors []string
	// EmailHint is the masked address the emailed code goes to when one of
	// the factors is "email", else "".
	EmailHint string
	// Passkey is the WebAuthn request options when one of the factors is a
	// passkey, else nil; passed to the browser as they are.
	Passkey json.RawMessage
}

func (e *ErrTwoFactorRequired) Error() string {
	return "auth: two-factor authentication required"
}

// ErrResetNeedsAdministrator means a reset on the bundled server can't be
// proven by the person: their only second factor is the emailed code, and the
// reset link went to that same inbox.
var ErrResetNeedsAdministrator = errors.New("auth: the reset needs an administrator")

// ErrLastFactor means a change would remove the person's only second factor
// while their domain requires one.
var ErrLastFactor = errors.New("auth: the domain requires a second factor; this is the only one")

// ErrManagedByServer means the person's second factor is kept by the
// bundled mail server, not by Eigenpost: its own two-factor routes don't apply.
var ErrManagedByServer = errors.New("auth: the second factor is kept by the mail server")

// ErrFactorsNotOnServer means the person's primary mailbox isn't on the
// bundled server signed in with tokens, so the mail server keeps no factor
// for it.
var ErrFactorsNotOnServer = errors.New("auth: the mailbox's second factor isn't kept by the mail server")

// ErrNoFactorHere means the password was right but none of the account's
// second factors can be used from here: it has only passkeys, made for another
// address, and no recovery codes.
var ErrNoFactorHere = errors.New("auth: none of the account's second factors can be used here")

// ErrPasskeysOff means signing in with a passkey isn't set up: there is no
// bundled server with an identity service.
var ErrPasskeysOff = errors.New("auth: passkey sign-in isn't set up")

// ErrNoPasskey means a passkey check of someone without a passkey at the
// mail server.
var ErrNoPasskey = errors.New("auth: no passkey to check")

// ErrPasskeyRefused is a passkey the mail server didn't accept as proof, or
// one with no check started for it.
var ErrPasskeyRefused = errors.New("auth: the passkey was refused")

// ErrProviderAccount means the account signs in through Google or
// Microsoft, so it has no password to set.
var ErrProviderAccount = fmt.Errorf("auth: the account signs in through its provider and has no password")

// ErrNoPassword means the User signs in through Google or Microsoft and has
// no Eigenpost password to change, reset or recover.
var ErrNoPassword = fmt.Errorf("auth: the user signs in through a provider and has no password")

// ErrAccountExists means the person already has an account for the address
// they tried to add.
var ErrAccountExists = fmt.Errorf("auth: the user already has an account for this address")

// ErrAccountMismatch means a provider sign-in meant to renew or switch an
// account signed in as another address, or at another provider.
var ErrAccountMismatch = fmt.Errorf("auth: the provider sign-in is not for this account")

// ErrProviderGrantNeeded means the provider gave no refresh token where one
// has to be stored; asking again with consent gets one.
var ErrProviderGrantNeeded = fmt.Errorf("auth: the provider gave no grant to store")

// ErrPrimaryAccountImmutable is returned by RemoveAccount when accountID is
// the caller's primary Mail Account. Unconditional -- there is no
// force/override path.
var ErrPrimaryAccountImmutable = fmt.Errorf("auth: primary mail account cannot be removed")

// ErrMailAccountNotFound means the account doesn't exist or isn't the
// caller's (the API answers 404 for both, so a non-owner never learns
// whether it exists).
var ErrMailAccountNotFound = fmt.Errorf("auth: mail account not found")

// ErrSignatureNotFound means the signature doesn't exist or isn't the
// caller's.
var ErrSignatureNotFound = fmt.Errorf("auth: signature not found")

// ErrTooManySignatures means the User already has MaxSignatures.
var ErrTooManySignatures = fmt.Errorf("auth: at most %d signatures", MaxSignatures)

// SignatureFieldError names the request field holding a signature id that
// isn't one of the caller's.
type SignatureFieldError struct {
	Field string
}

func (e *SignatureFieldError) Error() string {
	return "auth: " + e.Field + " is not one of the user's signatures"
}

func (e *SignatureFieldError) Unwrap() error { return ErrSignatureNotFound }

// ErrNotAdministrator is returned by AdminDisableTwoFactor/
// ListRecoveryActions when the calling User does not have the
// administrator role.
var ErrNotAdministrator = fmt.Errorf("auth: caller is not an administrator")

// ErrLastAdministrator means a change would leave nobody with the
// administrator role, so nothing changed.
var ErrLastAdministrator = fmt.Errorf("auth: the last administrator")

// ErrUnauthenticated is returned by CurrentUser (and, by extension, any
// caller resolving a session) when token does not map to a live, unexpired
// Session row. Missing and
// expired sessions are treated identically -- both simply "not logged in".
var ErrUnauthenticated = fmt.Errorf("auth: unauthenticated")

// ErrSignInRefused is CurrentUser's answer for a live Session whose User the
// access rules no longer let sign in; the User's Sessions are
// already deleted. It wraps ErrUnauthenticated, so callers that only know
// "not logged in" treat it the same.
var ErrSignInRefused = fmt.Errorf("%w: refused by the access rules", ErrUnauthenticated)

// ErrInvalidAccount is returned by AddAccount/UpdateCredentials when cfg's
// live pre-flight connectivity check fails for any of its configured
// protocols (IMAP required, SMTP/Sieve optional), mirroring
// internal/smtp.ErrInvalidMessage's "a struct type wrapping the specific
// validation failure" shape and mapping to the 422
// invalid_account response (docs/api/accounts.md#add-an-account) at the handler layer.
type ErrInvalidAccount struct {
	// Err is the underlying live-check failure -- typically an
	// *imap.ErrUnavailable/*imap.ErrReauthRequired, or the smtp/sieve
	// package's equivalents, propagated as-is via Unwrap so callers can
	// still errors.As into the specific protocol failure if needed.
	Err error
}

func (e *ErrInvalidAccount) Error() string {
	return fmt.Sprintf("auth: invalid account configuration: %v", e.Err)
}

// Unwrap allows errors.Is/errors.As to reach the wrapped live-check error.
func (e *ErrInvalidAccount) Unwrap() error {
	return e.Err
}

// ErrInvalidCode is returned by VerifyTwoFactor (a wrong code from the
// authenticator app during enrollment, or no enrollment currently pending)
// and by CompleteTwoFactorLogin's handler-level mapping of a wrong/missing
// TOTP or recovery code (the 422 invalid_code response for
// POST /api/v1/auth/2fa/verify; CompleteTwoFactorLogin itself returns the
// shared ErrInvalidCredentials for its own wrong-code case, the same generic
// code as the first step, docs/api/accounts.md#second-factor).
var ErrInvalidCode = fmt.Errorf("auth: invalid two-factor code")

// ErrTwoFactorNotEnabled is returned by RegenerateRecoveryCodes when userID
// has no active Two-Factor Credential to regenerate recovery codes for.
// Mapped at the handler layer to the existing 404 not_found code
// (reusing an existing code rather than inventing a new one) since there
// is nothing to regenerate, mirroring "doesn't exist" semantics.
var ErrTwoFactorNotEnabled = fmt.Errorf("auth: two-factor authentication is not enabled")

// ErrInvalidAccessToken is returned by TokenSigner.VerifyAccessToken when
// token is malformed, its signature doesn't verify, or it wasn't signed by
// this TokenSigner's key. Deliberately generic (mirrors ErrInvalidCredentials'
// "don't help an attacker narrow down the failure reason" convention) --
// both this and ErrAccessTokenExpired map to the same 401 at the handler
// layer, but are kept distinguishable in Go code.
var ErrInvalidAccessToken = fmt.Errorf("auth: invalid access token")

// ErrAccessTokenExpired is returned by TokenSigner.VerifyAccessToken when
// token's signature verifies correctly but its embedded ExpiresAt is in the
// past.
var ErrAccessTokenExpired = fmt.Errorf("auth: access token expired")

// ErrUserNotFound is wrapped by Store lookups that find no User
// (FindUserBySignInAddress, SetSignInAddress), so Service can tell "no such
// User" apart from a storage failure without knowing the Store's driver.
var ErrUserNotFound = fmt.Errorf("auth: user not found")

// ErrSignInAddressTaken is wrapped by Store.SetSignInAddress when another
// User already has the address (users.sign_in_address is unique).
var ErrSignInAddressTaken = fmt.Errorf("auth: sign-in address already belongs to another user")

// ErrWrongAddress means the address's domain signs in only at SignInAt, and
// this request came to another address. It's decided before any password is
// checked, from the domain and whether the address is an administrator's,
// so it never says whether a password is right.
type ErrWrongAddress struct {
	SignInAt string
}

func (e *ErrWrongAddress) Error() string { return "auth: this address signs in at " + e.SignInAt }

// ErrTooManyAttempts is returned by Login and CompleteTwoFactorLogin when
// the address or the client IP has reached its failure limit. Nothing was
// looked up or dialled. From CompleteTwoFactorLogin it also means the
// pending sign-in was cancelled.
type ErrTooManyAttempts struct {
	// RetryAfter is how long until the oldest counted failure leaves the
	// window and an attempt is accepted again.
	RetryAfter time.Duration
}

func (e *ErrTooManyAttempts) Error() string {
	return fmt.Sprintf("auth: too many attempts, retry after %s", e.RetryAfter)
}

// ErrAccountNotAllowed is returned by AddAccount and AddAccountByAddress
// when the access rules refuse the mailbox, by a rule other than an outside
// service's. Nothing was
// looked up or dialled.
var ErrAccountNotAllowed = fmt.Errorf("auth: the access rules do not allow adding the mailbox")

// ErrExternalAccountOff is returned by AddAccount and AddAccountByAddress
// when the mailbox is at an outside mail service an administrator turned
// off for adding. Nothing was looked up (but the service's MX) or dialled.
type ErrExternalAccountOff struct {
	// Service names the outside service, such as "yahoo".
	Service string
}

func (e *ErrExternalAccountOff) Error() string {
	return "auth: accounts at " + e.Service + " may not be added"
}

// ErrDiscoveryFailed is returned by AddAccountByAddress when no servers were
// found for the address: the client asks for them instead.
var ErrDiscoveryFailed = fmt.Errorf("auth: no mail servers found for the address")
