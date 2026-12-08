// Package turnstile checks the human-check tokens the sign-in and
// forgotten-password pages send, with Cloudflare Turnstile's siteverify.
// A refused token always fails; Cloudflare being unreachable or broken lets
// the request through, so an outage there locks no one out.
package turnstile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// SecretEnv names the environment variable holding the widget's secret key.
const SecretEnv = "EIGENPOST_TURNSTILE_SECRET"

// VerifyURL is Cloudflare's siteverify endpoint.
const VerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// Timeout is how long Cloudflare gets to answer before the check is skipped.
const Timeout = 5 * time.Second

// The actions the pages render the widget with, one per route.
const (
	ActionSignIn         = "sign-in"
	ActionForgotPassword = "forgot-password"
)

// ErrRefused means the token is missing or Cloudflare didn't accept it.
var ErrRefused = errors.New("turnstile: human check failed")

// maxTokenLength is the longest token Cloudflare issues; a longer one can
// only be refused, so it isn't sent.
const maxTokenLength = 2048

// maxAnswerBytes bounds what is read of Cloudflare's answer, a small JSON object.
const maxAnswerBytes = 64 << 10

// Verifier checks tokens against one widget's secret.
type Verifier struct {
	siteKey string
	secret  string
	url     string
	timeout time.Duration
	client  *http.Client
}

// Option changes a Verifier; for tests.
type Option func(*Verifier)

// WithURL sends the checks to url instead of Cloudflare.
func WithURL(url string) Option { return func(v *Verifier) { v.url = url } }

// WithTimeout changes how long the answer is waited for.
func WithTimeout(d time.Duration) Option { return func(v *Verifier) { v.timeout = d } }

// New returns a Verifier for the widget with siteKey and its secret.
func New(siteKey, secret string, opts ...Option) *Verifier {
	v := &Verifier{siteKey: siteKey, secret: secret, url: VerifyURL, timeout: Timeout, client: &http.Client{}}
	for _, opt := range opts {
		opt(v)
	}
	return v
}

// SiteKey returns the widget's site key, which the pages render it with.
func (v *Verifier) SiteKey() string { return v.siteKey }

// testSecret reports whether the secret is one of Cloudflare's test secrets,
// which answer neither the real host nor the action.
func (v *Verifier) testSecret() bool {
	return strings.HasPrefix(v.secret, "1x") || strings.HasPrefix(v.secret, "2x") || strings.HasPrefix(v.secret, "3x")
}

type verifyRequest struct {
	Secret   string `json:"secret"`
	Response string `json:"response"`
	RemoteIP string `json:"remoteip,omitempty"`
}

type verifyAnswer struct {
	Success    bool     `json:"success"`
	Action     string   `json:"action"`
	Hostname   string   `json:"hostname"`
	ErrorCodes []string `json:"error-codes"`
}

// Verify checks token for action, from the client at remoteIP, on a request
// sent to host (a Host header, which may carry a port). It returns nil when
// the token is good or Cloudflare can't say, ErrRefused when it is missing
// or refused, and the context's error when the caller's context ends first.
func (v *Verifier) Verify(ctx context.Context, token, action string, remoteIP netip.Addr, host string) error {
	logger := slog.Default()
	if token == "" || len(token) > maxTokenLength {
		return ErrRefused
	}
	req := verifyRequest{Secret: v.secret, Response: token}
	if remoteIP.IsValid() {
		req.RemoteIP = remoteIP.String()
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("turnstile: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, v.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("turnstile: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logger.WarnContext(ctx, "human check skipped: Cloudflare did not answer", "action", action, "error", err)
		return nil
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			logger.DebugContext(ctx, "turnstile: closing the answer", "error", err)
		}
	}()
	if resp.StatusCode >= 500 {
		logger.WarnContext(ctx, "human check skipped: Cloudflare answered with an error", "action", action, "status", resp.StatusCode)
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logger.WarnContext(ctx, "human check skipped: Cloudflare's answer broke off", "action", action, "error", err)
		return nil
	}
	var answer verifyAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &answer) != nil {
		// Not an outage but an answer that makes no sense: refused, so a
		// broken check never quietly lets everyone through.
		logger.WarnContext(ctx, "human check refused: Cloudflare's answer could not be read", "action", action, "status", resp.StatusCode)
		return ErrRefused
	}
	if !answer.Success {
		if slices.ContainsFunc(answer.ErrorCodes, func(c string) bool { return strings.Contains(c, "secret") }) {
			// Every sign-in fails until the operator fixes the key.
			logger.WarnContext(ctx, "human check refused: Cloudflare refused the secret key ("+SecretEnv+")", "errorCodes", answer.ErrorCodes)
		} else {
			logger.InfoContext(ctx, "human check refused", "action", action, "errorCodes", answer.ErrorCodes)
		}
		return ErrRefused
	}
	if v.testSecret() {
		return nil
	}
	if answer.Action != action {
		logger.InfoContext(ctx, "human check refused: the token is for another action", "action", action, "tokenAction", answer.Action)
		return ErrRefused
	}
	if !strings.EqualFold(answer.Hostname, hostname(host)) {
		logger.InfoContext(ctx, "human check refused: the token is for another host", "host", hostname(host), "tokenHost", answer.Hostname)
		return ErrRefused
	}
	return nil
}

// hostname is a Host header without its port or brackets and trailing dot,
// as Cloudflare reports the page's host.
func hostname(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.TrimSuffix(host, ".")
}
