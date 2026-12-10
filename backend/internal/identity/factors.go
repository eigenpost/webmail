package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/proxyproto"
)

// Second factors are kept by the identity service: authenticator apps and
// passkeys, several of each, and one-use recovery codes. A password sign-in
// of an account with one continues with FactorGrant; a passkey alone signs in
// with PasskeyOptions and PasskeyGrant. The person manages their own with their
// access token, as for app passwords.

var (
	// ErrInvalidCode is an authenticator code the service refused while adding
	// an authenticator app.
	ErrInvalidCode = errors.New("identity: wrong authenticator code")
	// ErrInvalidCredential is a passkey the service refused to add.
	ErrInvalidCredential = errors.New("identity: the passkey was refused")
	// ErrLastFactor is removing the account's last factor while its domain
	// requires one.
	ErrLastFactor = errors.New("identity: the domain requires a second factor; this is the last one")
	// ErrSetupRequired is a token that works only to set up a second factor,
	// sent anywhere else.
	ErrSetupRequired = errors.New("identity: the account must set up a second factor first")
	// ErrFactorNeeded is a token from a sign-in without a second factor, for
	// something that needs one: making an app password while the domain
	// requires a factor.
	ErrFactorNeeded = errors.New("identity: this needs a sign-in with a second factor")
	// ErrNoPasskey is a passkey check of an account without a passkey.
	ErrNoPasskey = errors.New("identity: the account has no passkey")
	// ErrInvalidAddress is an address the service won't mail codes to: one
	// of the account's own.
	ErrInvalidAddress = errors.New("identity: codes can't be mailed to that address")
	// ErrCodeRequired is a password reset of an account with a second factor
	// that sent no code.
	ErrCodeRequired = errors.New("identity: the reset needs a second-factor code")
	// ErrNeedsAdministrator is a password reset of an account whose factors
	// can't be proven where a reset is made, which takes codes only: its only
	// factor is the emailed code (and the reset link went to that same
	// inbox), or it has passkeys and no recovery codes left.
	ErrNeedsAdministrator = errors.New("identity: only an administrator can reset this account's password")
)

// The factor methods of the factor grant.
const (
	MethodTOTP     = "totp"
	MethodRecovery = "recovery"
	MethodPasskey  = "passkey"
	MethodEmail    = "email"
)

// FactorRequest continues a password sign-in that needed a second factor.
type FactorRequest struct {
	FactorToken string // never logged
	// Method is MethodTOTP, MethodRecovery or MethodEmail with Code, or
	// MethodPasskey with Assertion (the browser's PublicKeyCredential as
	// JSON).
	Method    string
	Code      string // never logged
	Assertion json.RawMessage
	// Origin must be the one the password request named.
	Origin   string
	ClientIP netip.Addr
}

// FactorGrant finishes a password sign-in with its second factor. A wrong code
// or assertion is ErrFactor; a factor token unknown, used or ended after too
// many wrong codes ErrCredentials; a visitor over the service's limit
// *TooManyAttemptsError; anything else ErrUnavailable.
func (c *Client) FactorGrant(ctx context.Context, req FactorRequest) (Grant, error) {
	form := url.Values{"grant_type": {"factor"}, "factor_token": {req.FactorToken}, "method": {req.Method}}
	switch req.Method {
	case MethodTOTP, MethodRecovery, MethodEmail:
		if strings.TrimSpace(req.Code) == "" {
			return Grant{}, fmt.Errorf("identity: factor grant: %w", ErrFactor)
		}
		form.Set("code", req.Code)
	case MethodPasskey:
		if len(req.Assertion) == 0 || req.Origin == "" {
			return Grant{}, fmt.Errorf("identity: factor grant: %w", ErrFactor)
		}
		form.Set("assertion", string(req.Assertion))
	default:
		return Grant{}, fmt.Errorf("identity: factor grant: unknown method: %w", ErrFactor)
	}
	if req.FactorToken == "" {
		return Grant{}, fmt.Errorf("identity: factor grant: %w", ErrCredentials)
	}
	if req.Origin != "" {
		form.Set("origin", req.Origin)
	}
	if req.ClientIP.IsValid() {
		form.Set("client_ip", req.ClientIP.String())
	}
	return c.grant(ctx, "factor grant", form)
}

// SendFactorEmail mails a code to the address of the account's email factor,
// for the sign-in factorToken continues; the factor token stays valid. A new
// code replaces the last. *TooManyCodesError past the account's sending
// limit, *TooManyAttemptsError past the visitor's; a factor token unknown,
// used or ended ErrCredentials; anything else ErrUnavailable.
func (c *Client) SendFactorEmail(ctx context.Context, factorToken string, clientIP netip.Addr) error {
	const step = "mailing a sign-in code"
	if factorToken == "" {
		return fmt.Errorf("identity: %s: %w", step, ErrCredentials)
	}
	form := url.Values{"grant_type": {"factor_email"}, "factor_token": {factorToken}}
	if clientIP.IsValid() {
		form.Set("client_ip", clientIP.String())
	}
	resp, err := c.post(ctx, c.token, form)
	if err != nil {
		return c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return c.failed(ctx, step, err)
	}
	var refusal errorAnswer
	if err := json.Unmarshal(body, &refusal); err != nil {
		refusal = errorAnswer{}
	}
	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return tooMany(resp, refusal.Error)
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case resp.StatusCode == http.StatusBadRequest && refusal.Error == "invalid_grant":
		// The factor token is gone: expired, used, or ended after too many
		// wrong codes. Whatever the reason, the sign-in starts again.
		return fmt.Errorf("identity: %s: refused (%s): %w", step, safeCode(refusal.Reason), ErrCredentials)
	default:
		return fmt.Errorf("identity: %s: status %d (%s): %w", step, resp.StatusCode, safeCode(refusal.Error), ErrUnavailable)
	}
}

// tooMany is a 429 answer: the account's code limit when error says so, else
// the visitor's.
func tooMany(resp *http.Response, code string) error {
	wait := retryAfter(resp.Header.Get("Retry-After"))
	if code == "too_many_codes" {
		return &TooManyCodesError{RetryAfter: wait}
	}
	return &TooManyAttemptsError{RetryAfter: wait}
}

// CheckReset asks whether a password reset of the mailbox address may go on,
// given code (an authenticator or recovery code, "" for none): nil when the
// account has no second factor or code is right (a recovery code is used up).
// ErrCodeRequired when it has a factor and code is empty, ErrInvalidCode for
// a wrong one, ErrNeedsAdministrator when no code it could send would do;
// ErrNotFound for an address the service doesn't know;
// *TooManyAttemptsError past the visitor's limits; anything else
// ErrUnavailable. It needs no token of the person's, who has none during a
// reset; the client's own credentials vouch for the request.
func (c *Client) CheckReset(ctx context.Context, address, code string, clientIP netip.Addr) error {
	const step = "checking a reset's second factor"
	form := url.Values{"address": {address}, "code": {strings.TrimSpace(code)}}
	if clientIP.IsValid() {
		form.Set("client_ip", clientIP.String())
	} else if ip := proxyproto.ClientFrom(ctx); ip.IsValid() {
		form.Set("client_ip", ip.String())
	}
	resp, err := c.post(ctx, c.resetCheck, form)
	if err != nil {
		return c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return c.failed(ctx, step, err)
	}
	var refusal errorAnswer
	if err := json.Unmarshal(body, &refusal); err != nil {
		refusal = errorAnswer{}
	}
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return tooMany(resp, refusal.Error)
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case resp.StatusCode == http.StatusConflict && refusal.Error == "code_required":
		return fmt.Errorf("identity: %s: %w", step, ErrCodeRequired)
	case resp.StatusCode == http.StatusConflict && refusal.Error == "needs_administrator":
		return fmt.Errorf("identity: %s: %w", step, ErrNeedsAdministrator)
	case resp.StatusCode == http.StatusNotFound && refusal.Error == "not_found":
		return fmt.Errorf("identity: %s: %w", step, ErrNotFound)
	case resp.StatusCode == http.StatusBadRequest && refusal.Error == "invalid_code":
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidCode)
	default:
		return fmt.Errorf("identity: %s: status %d (%s): %w", step, resp.StatusCode, safeCode(refusal.Error), ErrUnavailable)
	}
}

// PasskeyChallenge starts a sign-in with a passkey alone.
type PasskeyChallenge struct {
	// Options are the WebAuthn request options, for the browser as they are.
	Options json.RawMessage
	// Token is the passkey token PasskeyGrant takes, once, for 5 minutes;
	// never logged.
	Token string
}

// PasskeyOptions asks for the options of a sign-in with a passkey alone, for
// the page at origin whose relying party is rpID. Anything but an answer is
// ErrUnavailable: a refused origin is this client's setup, never the person's.
func (c *Client) PasskeyOptions(ctx context.Context, rpID, origin string) (PasskeyChallenge, error) {
	const step = "passkey options"
	resp, err := c.post(ctx, c.token, url.Values{"grant_type": {"passkey_options"}, "rp_id": {rpID}, "origin": {origin}})
	if err != nil {
		return PasskeyChallenge{}, c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return PasskeyChallenge{}, c.failed(ctx, step, err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		var a struct {
			Options      json.RawMessage `json:"options"`
			PasskeyToken string          `json:"passkey_token"`
		}
		if err := json.Unmarshal(body, &a); err != nil || a.PasskeyToken == "" || len(a.Options) == 0 || string(a.Options) == "null" {
			return PasskeyChallenge{}, fmt.Errorf("identity: %s: unreadable answer: %w", step, ErrUnavailable)
		}
		return PasskeyChallenge{Options: a.Options, Token: a.PasskeyToken}, nil
	case http.StatusUnauthorized:
		return PasskeyChallenge{}, fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case http.StatusTooManyRequests:
		return PasskeyChallenge{}, &TooManyAttemptsError{RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	default:
		var refusal errorAnswer
		if err := json.Unmarshal(body, &refusal); err != nil {
			refusal.Error = ""
		}
		if resp.StatusCode == http.StatusBadRequest && refusal.Error == "invalid_request" {
			// The origin isn't one of the client's.
			return PasskeyChallenge{}, fmt.Errorf("identity: %s: %w", step, ErrInvalidRequest)
		}
		return PasskeyChallenge{}, fmt.Errorf("identity: %s: status %d (%s): %w", step, resp.StatusCode, safeCode(refusal.Error), ErrUnavailable)
	}
}

// PasskeyRequest signs in with a passkey alone.
type PasskeyRequest struct {
	Token     string // the PasskeyChallenge's; never logged
	Assertion json.RawMessage
	// Origin must be the one PasskeyOptions named.
	Origin    string
	ClientIP  netip.Addr
	UserAgent string
}

// PasskeyGrant signs in with a passkey, without a password: the account is the
// passkey's, named in the Grant's Email. A refused passkey or an unknown,
// used or expired token is ErrCredentials; a visitor over the service's limit
// *TooManyAttemptsError; anything else ErrUnavailable.
func (c *Client) PasskeyGrant(ctx context.Context, req PasskeyRequest) (Grant, error) {
	if req.Token == "" || len(req.Assertion) == 0 || req.Origin == "" {
		return Grant{}, fmt.Errorf("identity: passkey grant: %w", ErrCredentials)
	}
	form := url.Values{
		"grant_type":    {"passkey"},
		"passkey_token": {req.Token},
		"assertion":     {string(req.Assertion)},
		"origin":        {req.Origin},
	}
	if req.ClientIP.IsValid() {
		form.Set("client_ip", req.ClientIP.String())
	}
	if ua := truncate(req.UserAgent, maxUserAgent); ua != "" {
		form.Set("user_agent", ua)
	}
	return c.grant(ctx, "passkey grant", form)
}

// Factor is one of an account's second factors, never its secret.
type Factor struct {
	ID int64
	// Type is "totp", "passkey" or "email".
	Type string
	// Name is the person's; for an email factor, its address masked.
	Name string
	// Created is when it was added; LastUsed is zero until first used.
	Created  time.Time
	LastUsed time.Time
}

// FactorList is an account's factors, oldest first, and how many of its
// recovery codes are left.
type FactorList struct {
	Factors           []Factor
	RecoveryCodesLeft int
}

// TOTPEnrollment starts adding an authenticator app.
type TOTPEnrollment struct {
	EnrollToken string // never logged
	Secret      string // never logged
	// URI is the otpauth:// address for a QR code.
	URI string
}

// PasskeyEnrollment starts adding a passkey.
type PasskeyEnrollment struct {
	EnrollToken string // never logged
	// Options are the WebAuthn creation options, for the browser as they are.
	Options json.RawMessage
}

// factorAnswer is a factor as the service answers it.
type factorAnswer struct {
	ID       json.RawMessage `json:"id"`
	Type     string          `json:"type"`
	Name     string          `json:"name"`
	Created  time.Time       `json:"created"`
	LastUsed *time.Time      `json:"lastUsed"`
	// RecoveryCodes come with the account's first factor only.
	RecoveryCodes []string `json:"recovery_codes"`
}

func (a factorAnswer) factor() (Factor, error) {
	id, err := answerID(a.ID)
	if err != nil {
		return Factor{}, err
	}
	f := Factor{ID: id, Type: a.Type, Name: a.Name, Created: a.Created}
	if a.LastUsed != nil {
		f.LastUsed = *a.LastUsed
	}
	return f, nil
}

// ListFactors lists the factors of the account accessToken names.
// ErrInvalidToken for a refused token; anything else ErrUnavailable.
func (c *Client) ListFactors(ctx context.Context, accessToken string) (FactorList, error) {
	const step = "listing second factors"
	var a struct {
		Factors           []factorAnswer `json:"factors"`
		RecoveryCodesLeft int            `json:"recoveryCodesLeft"`
	}
	if err := c.accountCall(ctx, step, c.factors+"/list", accessToken, nil, http.StatusOK, &a); err != nil {
		return FactorList{}, err
	}
	out := FactorList{Factors: make([]Factor, 0, len(a.Factors)), RecoveryCodesLeft: a.RecoveryCodesLeft}
	for _, fa := range a.Factors {
		f, err := fa.factor()
		if err != nil {
			return FactorList{}, fmt.Errorf("identity: %s: %w: %w", step, ErrUnavailable, err)
		}
		out.Factors = append(out.Factors, f)
	}
	return out, nil
}

// BeginTOTP starts adding an authenticator app: a new secret, shown once, and
// the token FinishTOTP takes within 10 minutes.
func (c *Client) BeginTOTP(ctx context.Context, accessToken string) (TOTPEnrollment, error) {
	const step = "starting an authenticator app"
	var a struct {
		EnrollToken string `json:"enroll_token"`
		Secret      string `json:"secret"`
		URI         string `json:"uri"`
	}
	if err := c.accountCall(ctx, step, c.factors+"/totp/begin", accessToken, nil, http.StatusOK, &a); err != nil {
		return TOTPEnrollment{}, err
	}
	if a.EnrollToken == "" || a.Secret == "" || !strings.HasPrefix(a.URI, "otpauth://") {
		return TOTPEnrollment{}, fmt.Errorf("identity: %s: incomplete answer: %w", step, ErrUnavailable)
	}
	return TOTPEnrollment{EnrollToken: a.EnrollToken, Secret: a.Secret, URI: a.URI}, nil
}

// FinishTOTP adds the authenticator app BeginTOTP started, given a code from
// it, and returns it with the account's recovery codes when it is the first
// factor (nil otherwise). ErrInvalidCode for a wrong code; ErrInvalidRequest
// for an unknown or expired enroll token or a name refused; ErrInvalidToken;
// anything else ErrUnavailable.
func (c *Client) FinishTOTP(ctx context.Context, accessToken, enrollToken, code, name string) (Factor, []string, error) {
	form := url.Values{"enroll_token": {enrollToken}, "code": {code}, "name": {name}}
	return c.addFactor(ctx, "adding an authenticator app", c.factors+"/totp/finish", accessToken, form)
}

// BeginPasskey starts adding a passkey for the page at origin whose relying
// party is rpID: the options for the browser and the token FinishPasskey
// takes within 10 minutes.
func (c *Client) BeginPasskey(ctx context.Context, accessToken, rpID, origin string) (PasskeyEnrollment, error) {
	const step = "starting a passkey"
	var a struct {
		EnrollToken string          `json:"enroll_token"`
		Options     json.RawMessage `json:"options"`
	}
	form := url.Values{"rp_id": {rpID}, "origin": {origin}}
	if err := c.accountCall(ctx, step, c.factors+"/passkey/begin", accessToken, form, http.StatusOK, &a); err != nil {
		return PasskeyEnrollment{}, err
	}
	if a.EnrollToken == "" || len(a.Options) == 0 || string(a.Options) == "null" {
		return PasskeyEnrollment{}, fmt.Errorf("identity: %s: incomplete answer: %w", step, ErrUnavailable)
	}
	return PasskeyEnrollment{EnrollToken: a.EnrollToken, Options: a.Options}, nil
}

// FinishPasskey adds the passkey BeginPasskey started from the browser's
// credential, as FinishTOTP does. ErrInvalidCredential for a credential the
// service refuses.
func (c *Client) FinishPasskey(ctx context.Context, accessToken, enrollToken string, credential json.RawMessage, origin, name string) (Factor, []string, error) {
	form := url.Values{"enroll_token": {enrollToken}, "credential": {string(credential)}, "origin": {origin}, "name": {name}}
	return c.addFactor(ctx, "adding a passkey", c.factors+"/passkey/finish", accessToken, form)
}

// BeginEmail starts adding the email factor for address, which gets a code;
// the token FinishEmail takes within 10 minutes. ErrInvalidAddress for one of
// the account's own addresses, ErrExists when the account has an email factor
// already, *TooManyCodesError past the account's sending limit,
// ErrInvalidToken; anything else ErrUnavailable.
func (c *Client) BeginEmail(ctx context.Context, accessToken, address string) (string, error) {
	const step = "starting an email factor"
	var a struct {
		EnrollToken string `json:"enroll_token"`
	}
	if err := c.accountCall(ctx, step, c.factors+"/email/begin", accessToken, url.Values{"address": {address}}, http.StatusOK, &a); err != nil {
		return "", err
	}
	if a.EnrollToken == "" {
		return "", fmt.Errorf("identity: %s: incomplete answer: %w", step, ErrUnavailable)
	}
	return a.EnrollToken, nil
}

// FinishEmail adds the email factor BeginEmail started, given the code mailed,
// as FinishTOTP does. ErrInvalidCode for a wrong code.
func (c *Client) FinishEmail(ctx context.Context, accessToken, enrollToken, code string) (Factor, []string, error) {
	form := url.Values{"enroll_token": {enrollToken}, "code": {code}}
	return c.addFactor(ctx, "adding an email factor", c.factors+"/email/finish", accessToken, form)
}

func (c *Client) addFactor(ctx context.Context, step, endpoint, accessToken string, form url.Values) (Factor, []string, error) {
	var a factorAnswer
	if err := c.accountCall(ctx, step, endpoint, accessToken, form, http.StatusCreated, &a); err != nil {
		return Factor{}, nil, err
	}
	f, err := a.factor()
	if err != nil {
		return Factor{}, nil, fmt.Errorf("identity: %s: %w: %w", step, ErrUnavailable, err)
	}
	return f, a.RecoveryCodes, nil
}

// RemoveFactor removes one of the account's factors. ErrNotFound for one it
// doesn't have, ErrLastFactor for its last while the domain requires one,
// ErrInvalidToken; anything else ErrUnavailable.
func (c *Client) RemoveFactor(ctx context.Context, accessToken string, id int64) error {
	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	return c.accountCall(ctx, "removing a second factor", c.factors+"/remove", accessToken, form, http.StatusNoContent, nil)
}

// RegenerateRecoveryCodes replaces the account's recovery codes with ten new
// ones, shown this once.
func (c *Client) RegenerateRecoveryCodes(ctx context.Context, accessToken string) ([]string, error) {
	const step = "replacing recovery codes"
	var a struct {
		Codes []string `json:"codes"`
	}
	if err := c.accountCall(ctx, step, c.factors+"/recovery", accessToken, nil, http.StatusOK, &a); err != nil {
		return nil, err
	}
	if len(a.Codes) == 0 {
		return nil, fmt.Errorf("identity: %s: no codes in the answer: %w", step, ErrUnavailable)
	}
	return a.Codes, nil
}

// BeginVerify starts checking that the signed-in person holds one of the
// account's passkeys now, before a sensitive change: the WebAuthn request
// options for the browser, and the token VerifyFactor takes back with the
// assertion, within 5 minutes. ErrNoPasskey without one.
func (c *Client) BeginVerify(ctx context.Context, accessToken, rpID, origin string) (PasskeyChallenge, error) {
	const step = "starting a passkey check"
	var a struct {
		VerifyToken string          `json:"verify_token"`
		Options     json.RawMessage `json:"options"`
	}
	form := url.Values{"rp_id": {rpID}, "origin": {origin}}
	if err := c.accountCall(ctx, step, c.factors+"/verify/begin", accessToken, form, http.StatusOK, &a); err != nil {
		return PasskeyChallenge{}, err
	}
	if a.VerifyToken == "" || len(a.Options) == 0 || string(a.Options) == "null" {
		return PasskeyChallenge{}, fmt.Errorf("identity: %s: incomplete answer: %w", step, ErrUnavailable)
	}
	return PasskeyChallenge{Options: a.Options, Token: a.VerifyToken}, nil
}

// FactorCheck is proof that the person holds a second factor now: Code (an
// authenticator or recovery code), or VerifyToken from BeginVerify with the
// passkey's Assertion and the Origin it was made at.
type FactorCheck struct {
	Code        string // never logged
	VerifyToken string // never logged
	Assertion   json.RawMessage
	Origin      string
	// ClientIP is the person's address, whose limits a wrong answer counts
	// against.
	ClientIP netip.Addr
}

// VerifyFactor checks a FactorCheck; it changes nothing but the factor's last
// use, and uses up a recovery code. ErrInvalidCode or ErrInvalidCredential for
// a wrong one, *TooManyAttemptsError past the visitor's limits.
func (c *Client) VerifyFactor(ctx context.Context, accessToken string, check FactorCheck) error {
	form := url.Values{}
	if check.Code != "" {
		form.Set("code", check.Code)
	} else {
		form.Set("verify_token", check.VerifyToken)
		form.Set("assertion", string(check.Assertion))
		form.Set("origin", check.Origin)
	}
	if check.ClientIP.IsValid() {
		form.Set("client_ip", check.ClientIP.String())
	}
	return c.accountCall(ctx, "checking a second factor", c.factors+"/verify", accessToken, form, http.StatusNoContent, nil)
}

// ImportFactor gives an account without factors an authenticator app made
// elsewhere, with its secret (base32) and the hashes of its unused recovery
// codes (hex of sha256 of the trimmed, upper-cased code), so the same app and
// codes keep working. ErrExists when the account has a factor already;
// ErrInvalidRequest for a secret or hash refused; ErrInvalidToken; anything
// else ErrUnavailable.
func (c *Client) ImportFactor(ctx context.Context, accessToken, secret string, recoveryHashes []string) error {
	form := url.Values{"totp_secret": {secret}, "recovery_hashes": {strings.Join(recoveryHashes, ",")}}
	return c.accountCall(ctx, "importing an authenticator app", c.factors+"/import", accessToken, form, http.StatusCreated, nil)
}

// accountCall posts form with the person's access token to endpoint and
// decodes a want answer into result, nil for none. The person's address goes
// along, so what the mail server records and puts in its alerts is where they
// are, not this server. The errors never hold the form, the token or the
// answer's body.
func (c *Client) accountCall(ctx context.Context, step, endpoint, accessToken string, form url.Values, want int, result any) error {
	return c.accountCallUpTo(ctx, step, endpoint, accessToken, form, want, maxAnswer, result)
}

// accountCallUpTo is accountCall reading up to limit bytes of the answer.
func (c *Client) accountCallUpTo(ctx context.Context, step, endpoint, accessToken string, form url.Values, want int, limit int64, result any) error {
	if accessToken == "" {
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidToken)
	}
	if form == nil {
		form = url.Values{}
	}
	form.Set("access_token", accessToken)
	if ip := proxyproto.ClientFrom(ctx); ip.IsValid() && form.Get("client_ip") == "" {
		form.Set("client_ip", ip.String())
	}
	resp, err := c.post(ctx, endpoint, form)
	if err != nil {
		return c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return c.failed(ctx, step, err)
	}
	if resp.StatusCode == want {
		if result == nil {
			return nil
		}
		if err := json.NewDecoder(bytes.NewReader(body)).Decode(result); err != nil {
			return fmt.Errorf("identity: %s: unreadable answer: %w", step, ErrUnavailable)
		}
		return nil
	}

	var refusal errorAnswer
	if err := json.Unmarshal(body, &refusal); err != nil {
		refusal.Error = ""
	}
	known := map[int]map[string]error{
		http.StatusUnauthorized: {"invalid_token": ErrInvalidToken},
		http.StatusForbidden:    {"setup_required": ErrSetupRequired, "factor_required": ErrFactorNeeded},
		http.StatusConflict:     {"exists": ErrExists, "last_factor": ErrLastFactor, "no_passkey": ErrNoPasskey},
		http.StatusNotFound:     {"not_found": ErrNotFound},
		http.StatusBadRequest: {
			"invalid_address":    ErrInvalidAddress,
			"invalid_request":    ErrInvalidRequest,
			"invalid_code":       ErrInvalidCode,
			"invalid_credential": ErrInvalidCredential,
		},
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return tooMany(resp, refusal.Error)
	}
	if e, ok := known[resp.StatusCode][refusal.Error]; ok {
		return fmt.Errorf("identity: %s: %w", step, e)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	}
	return fmt.Errorf("identity: %s: status %d (%s): %w", step, resp.StatusCode, safeCode(refusal.Error), ErrUnavailable)
}

// FactorGrant is Client.FactorGrant, naming the visitor WithVisitor names
// when the request names none.
func (t *Tokens) FactorGrant(ctx context.Context, req FactorRequest) (Grant, error) {
	if !req.ClientIP.IsValid() && t.visitor != nil {
		req.ClientIP, _ = t.visitor(ctx)
	}
	return t.client.FactorGrant(ctx, req)
}

// SendFactorEmail is Client.SendFactorEmail, naming the visitor WithVisitor
// names when clientIP is the zero value.
func (t *Tokens) SendFactorEmail(ctx context.Context, factorToken string, clientIP netip.Addr) error {
	if !clientIP.IsValid() && t.visitor != nil {
		clientIP, _ = t.visitor(ctx)
	}
	return t.client.SendFactorEmail(ctx, factorToken, clientIP)
}

// CheckReset is Client.CheckReset, naming the visitor WithVisitor names when
// clientIP is the zero value.
func (t *Tokens) CheckReset(ctx context.Context, address, code string, clientIP netip.Addr) error {
	if !clientIP.IsValid() && t.visitor != nil {
		clientIP, _ = t.visitor(ctx)
	}
	return t.client.CheckReset(ctx, address, code, clientIP)
}

// BeginEmail is Client.BeginEmail with accountID's access token.
func (t *Tokens) BeginEmail(ctx context.Context, userID, accountID, address string) (string, error) {
	var out string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.BeginEmail(ctx, token, address)
		return err
	})
	return out, err
}

// FinishEmail is Client.FinishEmail with accountID's access token, renewed
// after as for FinishTOTP.
func (t *Tokens) FinishEmail(ctx context.Context, userID, accountID, enrollToken, code string) (Factor, []string, error) {
	var f Factor
	var codes []string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		f, codes, err = t.client.FinishEmail(ctx, token, enrollToken, code)
		return err
	})
	if err == nil {
		t.Renew(accountID)
	}
	return f, codes, err
}

// PasskeyOptions is Client.PasskeyOptions.
func (t *Tokens) PasskeyOptions(ctx context.Context, rpID, origin string) (PasskeyChallenge, error) {
	return t.client.PasskeyOptions(ctx, rpID, origin)
}

// PasskeyGrant is Client.PasskeyGrant, naming the visitor WithVisitor names
// when the request names none.
func (t *Tokens) PasskeyGrant(ctx context.Context, req PasskeyRequest) (Grant, error) {
	if !req.ClientIP.IsValid() && req.UserAgent == "" && t.visitor != nil {
		req.ClientIP, req.UserAgent = t.visitor(ctx)
	}
	return t.client.PasskeyGrant(ctx, req)
}

// BeginVerify is Client.BeginVerify with accountID's access token.
func (t *Tokens) BeginVerify(ctx context.Context, userID, accountID, rpID, origin string) (PasskeyChallenge, error) {
	var out PasskeyChallenge
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.BeginVerify(ctx, token, rpID, origin)
		return err
	})
	return out, err
}

// VerifyFactor is Client.VerifyFactor with accountID's access token, naming
// the visitor WithVisitor names when the check names none.
func (t *Tokens) VerifyFactor(ctx context.Context, userID, accountID string, check FactorCheck) error {
	if !check.ClientIP.IsValid() && t.visitor != nil {
		check.ClientIP, _ = t.visitor(ctx)
	}
	return t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.VerifyFactor(ctx, token, check)
	})
}

// ListFactors is Client.ListFactors with accountID's access token, renewed as
// for ListAppPasswords.
func (t *Tokens) ListFactors(ctx context.Context, userID, accountID string) (FactorList, error) {
	var out FactorList
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.ListFactors(ctx, token)
		return err
	})
	return out, err
}

// BeginTOTP is Client.BeginTOTP with accountID's access token.
func (t *Tokens) BeginTOTP(ctx context.Context, userID, accountID string) (TOTPEnrollment, error) {
	var out TOTPEnrollment
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.BeginTOTP(ctx, token)
		return err
	})
	return out, err
}

// FinishTOTP is Client.FinishTOTP with accountID's access token. Adding the
// first factor ends the token's setup state, so the next use renews it.
func (t *Tokens) FinishTOTP(ctx context.Context, userID, accountID, enrollToken, code, name string) (Factor, []string, error) {
	var f Factor
	var codes []string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		f, codes, err = t.client.FinishTOTP(ctx, token, enrollToken, code, name)
		return err
	})
	if err == nil {
		t.Renew(accountID)
	}
	return f, codes, err
}

// BeginPasskey is Client.BeginPasskey with accountID's access token.
func (t *Tokens) BeginPasskey(ctx context.Context, userID, accountID, rpID, origin string) (PasskeyEnrollment, error) {
	var out PasskeyEnrollment
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.BeginPasskey(ctx, token, rpID, origin)
		return err
	})
	return out, err
}

// FinishPasskey is Client.FinishPasskey with accountID's access token, renewed
// after as for FinishTOTP.
func (t *Tokens) FinishPasskey(ctx context.Context, userID, accountID, enrollToken string, credential json.RawMessage, origin, name string) (Factor, []string, error) {
	var f Factor
	var codes []string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		f, codes, err = t.client.FinishPasskey(ctx, token, enrollToken, credential, origin, name)
		return err
	})
	if err == nil {
		t.Renew(accountID)
	}
	return f, codes, err
}

// RemoveFactor is Client.RemoveFactor with accountID's access token.
func (t *Tokens) RemoveFactor(ctx context.Context, userID, accountID string, id int64) error {
	return t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.RemoveFactor(ctx, token, id)
	})
}

// RegenerateRecoveryCodes is Client.RegenerateRecoveryCodes with accountID's
// access token.
func (t *Tokens) RegenerateRecoveryCodes(ctx context.Context, userID, accountID string) ([]string, error) {
	var out []string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.RegenerateRecoveryCodes(ctx, token)
		return err
	})
	return out, err
}

// ImportFactor is Client.ImportFactor with accountID's access token, renewed
// after as for FinishTOTP.
func (t *Tokens) ImportFactor(ctx context.Context, userID, accountID, secret string, recoveryHashes []string) error {
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.ImportFactor(ctx, token, secret, recoveryHashes)
	})
	if err == nil {
		t.Renew(accountID)
	}
	return err
}
