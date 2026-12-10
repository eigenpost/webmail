// Package identity talks to the bundled mail server's identity service, which
// trades a mailbox's password for tokens once, so Eigenpost keeps no password
// for mailboxes on that server. IMAP, SMTP and ManageSieve then sign in with
// short-lived access tokens over XOAUTH2, and CalDAV with a Bearer header.
//
// Client makes the requests; Tokens keeps each account's access token in
// memory and renews it from the stored refresh token. Neither ever logs a
// password or a token.
package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrInvalidGrant means the service refused the password or refresh
	// token: the account must sign in again. The reasons below wrap it.
	ErrInvalidGrant = errors.New("identity: sign-in refused")
	// ErrCredentials is a wrong address or password, or a refresh token that
	// is unknown, expired or whose session ended.
	ErrCredentials = fmt.Errorf("%w: wrong address or password, or the session ended", ErrInvalidGrant)
	// ErrReused is a refresh token already replaced; the service ended its
	// session.
	ErrReused = fmt.Errorf("%w: a replaced refresh token was used again, and its session ended", ErrInvalidGrant)
	// ErrSystem is a system mailbox, which never gets a token.
	ErrSystem = fmt.Errorf("%w: a system mailbox", ErrInvalidGrant)
	// ErrDisabled is an account whose sign-in is disabled.
	ErrDisabled = fmt.Errorf("%w: sign-in is disabled for the account", ErrInvalidGrant)
	// ErrFactor is a wrong second factor: an authenticator or recovery code,
	// or a passkey assertion, the service refused. The factor token still
	// works, until the service ends it after too many.
	ErrFactor = fmt.Errorf("%w: wrong second factor", ErrInvalidGrant)

	// ErrUnavailable means the service couldn't be reached or answered
	// something unexpected: nothing is known about the password or token.
	ErrUnavailable = errors.New("identity: unavailable")
	// ErrInvalidClient means the service refused Eigenpost's client id or
	// secret: an operator's mistake, never the person's.
	ErrInvalidClient = fmt.Errorf("%w: the client id or secret was refused", ErrUnavailable)
)

// TooManyAttemptsError is the service refusing the visitor's address for a
// while, after too many failed sign-ins from it.
type TooManyAttemptsError struct {
	RetryAfter time.Duration
}

func (e *TooManyAttemptsError) Error() string {
	return fmt.Sprintf("identity: too many attempts; retry after %s", e.RetryAfter)
}

// FactorRequiredError is a right password for an account with a second
// factor: the sign-in continues with FactorGrant and the factor token. It
// unwraps to ErrInvalidGrant, so a stored password traded where no one can
// give the factor reads as a sign-in the person must make again.
type FactorRequiredError struct {
	// FactorToken continues the sign-in, once, for 5 minutes; never logged.
	FactorToken string
	// Factors are what the account can use: "totp", "passkey", "email",
	// "recovery".
	Factors []string
	// EmailHint is the masked address an emailed code goes to when one of
	// the factors is "email", else "".
	EmailHint string
	// PasskeyOptions are the WebAuthn request options when the account has a
	// passkey and the request named a relying party, else nil. They are passed
	// to the browser as they are.
	PasskeyOptions json.RawMessage
}

func (e *FactorRequiredError) Error() string {
	return "identity: the account needs its second factor"
}

func (e *FactorRequiredError) Unwrap() error { return ErrInvalidGrant }

// TooManyCodesError is the service refusing to mail another code to the
// account for a while: it sends a few a minute and an hour at most. Nothing
// else about the sign-in or the factor changes.
type TooManyCodesError struct {
	RetryAfter time.Duration
}

func (e *TooManyCodesError) Error() string {
	return fmt.Sprintf("identity: too many codes mailed; retry after %s", e.RetryAfter)
}

const (
	// requestTimeout bounds one request, so a service that stops answering
	// doesn't hold a sign-in or a mail connection waiting.
	requestTimeout = 15 * time.Second
	// maxAnswer bounds what is read of an answer; a real one is a few
	// hundred bytes.
	maxAnswer = 64 << 10
	// maxUserAgent is the longest user agent the service keeps.
	maxUserAgent = 200
	// defaultLifetime is assumed for an access token whose answer gave no
	// lifetime: the service's own.
	defaultLifetime = 15 * time.Minute
	// defaultRetryAfter is assumed for a 429 without a usable Retry-After.
	defaultRetryAfter = time.Minute
)

// Client makes requests to one identity service as one client.
type Client struct {
	token, revoke string
	// resetCheck is where a password reset checks the account's second
	// factor, without a token of the person's.
	resetCheck string
	// factors is where the person's second factors are listed, added and
	// removed, one path below it each.
	factors string
	// appPasswords is where the person's app passwords are listed, made and
	// removed, one path below it each.
	appPasswords string
	clientID     string
	secret       string
	http         *http.Client
	now          func() time.Time
}

// Option changes a Client.
type Option func(*Client)

// WithHTTPClient sends the requests through c, such as a test server's.
func WithHTTPClient(c *http.Client) Option {
	return func(cl *Client) { cl.http = c }
}

// NewClient returns a client of the identity service at baseURL (such as
// https://mail.example.com:1443/identity/) signing in as clientID with
// secret.
func NewClient(baseURL, clientID, secret string, opts ...Option) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("identity: %q is not an address like https://mail.example.com/identity/", baseURL)
	}
	if clientID == "" || secret == "" {
		return nil, errors.New("identity: a client id and secret are required")
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	c := &Client{
		token:        u.JoinPath("token").String(),
		revoke:       u.JoinPath("revoke").String(),
		resetCheck:   u.JoinPath("reset", "check").String(),
		factors:      u.JoinPath("factors").String(),
		appPasswords: u.JoinPath("app-passwords").String(),
		clientID:     clientID,
		secret:       secret,
		http:         &http.Client{Timeout: requestTimeout},
		now:          time.Now,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// PasswordRequest is a password to trade for tokens.
type PasswordRequest struct {
	// Username is an address of the mailbox.
	Username string
	Password string // never logged
	// ClientIP is the visitor signing in, for the service's limits and
	// history; the zero value sends none.
	ClientIP netip.Addr
	// UserAgent is the visitor's browser, kept with the session.
	UserAgent string
	// RPID and Origin name the page signing in (the host and
	// https://host[:port]), so an account with a passkey gets the options to
	// use it; empty asks for none.
	RPID   string
	Origin string
}

// Grant is what a password or refresh token was traded for.
type Grant struct {
	AccessToken  string // never logged
	Expiry       time.Time
	RefreshToken string // never logged
	SessionID    string
	// Account is the mail server's account name; Email the address signed
	// in with.
	Account string
	Email   string
	// Setup means the account's domain requires a second factor and it has
	// none: the tokens work only to set one up.
	Setup bool
}

// PasswordGrant trades a password for tokens. A right password for an
// account with a second factor is *FactorRequiredError. A refused one is
// ErrInvalidGrant (ErrCredentials, ErrSystem or ErrDisabled); a visitor over
// the service's limit *TooManyAttemptsError; anything else ErrUnavailable.
func (c *Client) PasswordGrant(ctx context.Context, req PasswordRequest) (Grant, error) {
	if req.Username == "" || req.Password == "" {
		// The service would answer invalid_request, which says nothing about
		// the person; an empty password is simply wrong.
		return Grant{}, fmt.Errorf("identity: password grant: %w", ErrCredentials)
	}
	form := url.Values{
		"grant_type": {"password"},
		"username":   {req.Username},
		"password":   {req.Password},
	}
	if req.ClientIP.IsValid() {
		form.Set("client_ip", req.ClientIP.String())
	}
	if ua := truncate(req.UserAgent, maxUserAgent); ua != "" {
		form.Set("user_agent", ua)
	}
	if req.RPID != "" && req.Origin != "" {
		form.Set("rp_id", req.RPID)
		form.Set("origin", req.Origin)
	}
	return c.grant(ctx, "password grant", form)
}

// Refresh trades a refresh token for new tokens. The answer carries a new
// refresh token and the old one stops working: using it again ends the
// session (ErrReused). A refused one is ErrInvalidGrant; anything else
// ErrUnavailable.
func (c *Client) Refresh(ctx context.Context, refreshToken string) (Grant, error) {
	if refreshToken == "" {
		return Grant{}, fmt.Errorf("identity: refresh: %w", ErrCredentials)
	}
	return c.grant(ctx, "refresh", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

// Revoke ends a session this client made. An unknown or ended session is no
// error.
func (c *Client) Revoke(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	resp, err := c.post(ctx, c.revoke, url.Values{"session_id": {sessionID}})
	if err != nil {
		return c.failed(ctx, "revoke", err)
	}
	defer closeBody(resp)
	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("identity: revoke: %w", ErrInvalidClient)
	default:
		return fmt.Errorf("identity: revoke: status %d: %w", resp.StatusCode, ErrUnavailable)
	}
}

// tokenAnswer is the token endpoint's success.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	SessionID    string `json:"session_id"`
	Account      string `json:"account"`
	Email        string `json:"email"`
	Setup        bool   `json:"setup"`
}

// errorAnswer is the token endpoint's refusal.
type errorAnswer struct {
	Error  string `json:"error"`
	Reason string `json:"reason"`
}

// factorRequiredAnswer is the password grant's answer for an account with a
// second factor.
type factorRequiredAnswer struct {
	Error          string          `json:"error"`
	FactorToken    string          `json:"factor_token"`
	Factors        []string        `json:"factors"`
	EmailHint      *string         `json:"email_hint"`
	PasskeyOptions json.RawMessage `json:"passkey_options"`
}

func (c *Client) grant(ctx context.Context, step string, form url.Values) (Grant, error) {
	resp, err := c.post(ctx, c.token, form)
	if err != nil {
		return Grant{}, c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return Grant{}, c.failed(ctx, step, err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var a tokenAnswer
		if err := json.Unmarshal(body, &a); err != nil {
			return Grant{}, fmt.Errorf("identity: %s: unreadable answer: %w", step, ErrUnavailable)
		}
		if a.AccessToken == "" || a.RefreshToken == "" || a.SessionID == "" || !strings.EqualFold(a.TokenType, "Bearer") {
			return Grant{}, fmt.Errorf("identity: %s: incomplete answer: %w", step, ErrUnavailable)
		}
		lifetime := defaultLifetime
		if a.ExpiresIn > 0 {
			lifetime = time.Duration(a.ExpiresIn) * time.Second
		}
		return Grant{
			AccessToken:  a.AccessToken,
			Expiry:       c.now().Add(lifetime),
			RefreshToken: a.RefreshToken,
			SessionID:    a.SessionID,
			Account:      a.Account,
			Email:        a.Email,
			Setup:        a.Setup,
		}, nil
	case http.StatusUnauthorized:
		var a factorRequiredAnswer
		if err := json.Unmarshal(body, &a); err == nil && a.Error == "factor_required" && a.FactorToken != "" {
			options := a.PasskeyOptions
			if string(options) == "null" {
				options = nil
			}
			need := &FactorRequiredError{FactorToken: a.FactorToken, Factors: a.Factors, PasskeyOptions: options}
			if a.EmailHint != nil {
				need.EmailHint = *a.EmailHint
			}
			return Grant{}, need
		}
		return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case http.StatusTooManyRequests:
		return Grant{}, &TooManyAttemptsError{RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	case http.StatusBadRequest:
		var a errorAnswer
		if err := json.Unmarshal(body, &a); err != nil {
			return Grant{}, fmt.Errorf("identity: %s: unreadable refusal: %w", step, ErrUnavailable)
		}
		if a.Error != "invalid_grant" {
			// invalid_request and unsupported_grant_type are this client's
			// fault, never the person's.
			return Grant{}, fmt.Errorf("identity: %s: refused (%s): %w", step, safeCode(a.Error), ErrUnavailable)
		}
		switch a.Reason {
		case "credentials":
			return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrCredentials)
		case "reused":
			return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrReused)
		case "system":
			return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrSystem)
		case "disabled":
			return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrDisabled)
		case "factor":
			return Grant{}, fmt.Errorf("identity: %s: %w", step, ErrFactor)
		default:
			return Grant{}, fmt.Errorf("identity: %s: refused (%s): %w", step, safeCode(a.Reason), ErrInvalidGrant)
		}
	default:
		return Grant{}, fmt.Errorf("identity: %s: status %d: %w", step, resp.StatusCode, ErrUnavailable)
	}
}

func (c *Client) post(ctx context.Context, endpoint string, form url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(c.clientID, c.secret)
	return c.http.Do(req)
}

// failed is a request that got no answer: the caller's cancellation, or the
// service unavailable. The error never holds the form, which a URL error
// doesn't carry for a POST anyway.
func (c *Client) failed(ctx context.Context, step string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("identity: %s: %w", step, ctxErr)
	}
	return fmt.Errorf("identity: %s: %w: %w", step, ErrUnavailable, err)
}

// closeBody drains and closes an answer, so its connection can be reused. A
// failure changes nothing about the answer already read, so it is only
// logged.
func closeBody(resp *http.Response) {
	_, drainErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswer))
	if err := errors.Join(drainErr, resp.Body.Close()); err != nil {
		slog.Default().Debug("identity: closing an answer failed", "error", err)
	}
}

// retryAfter reads a Retry-After in seconds; anything else waits the default.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return defaultRetryAfter
	}
	return time.Duration(n) * time.Second
}

// safeCode keeps an error code or reason from the answer when it is short
// and printable, for a log line.
func safeCode(code string) string {
	if code == "" || len(code) > 64 {
		return "error"
	}
	for _, r := range code {
		if r < 0x20 || r > 0x7e || r == ' ' {
			return "error"
		}
	}
	return code
}

// truncate cuts s to at most n characters.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
