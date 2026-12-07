package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"time"
)

// SessionCookieName is the name of the cookie carrying a Session's Token.
// A stored name kept from before the rename, so nobody is signed out.
const SessionCookieName = "imapio_session"

// DefaultSessionDuration is how long a Session lasts by default.
const DefaultSessionDuration = 30 * 24 * time.Hour

// sessionTokenBytes is chosen so the resulting base64-encoded token carries
// at least 128 bits of entropy; 32 raw bytes = 256 bits,
// comfortably over the minimum.
const sessionTokenBytes = 32

// GenerateSessionToken returns a new cryptographically random, URL-safe
// session token (crypto/rand, >=128 bits, so it can't be guessed). Never logged
// by any caller in this package.
func GenerateSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: session: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// NewSessionCookie builds the HttpOnly/SameSite=Strict cookie (out of
// scripts' reach and never sent cross-site) carrying token, expiring at
// expiresAt. secure controls the cookie's
// Secure attribute -- callers MUST pass true in any real deployment
// (the browser refuses to store a Secure cookie set over a plain HTTP
// response), and MAY pass false only for local development over plain
// HTTP (e.g. a Vite dev server on http://localhost), where the browser
// would otherwise silently discard the cookie and every subsequent
// request would appear unauthenticated.
func NewSessionCookie(token string, expiresAt time.Time, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
}

// ExpiredSessionCookie builds a cookie that immediately clears any existing
// session cookie in the browser (used on Logout). secure has the same
// meaning as NewSessionCookie's -- it MUST match whatever value the
// session cookie being cleared was originally set with, or the browser
// will treat this as a different cookie and fail to clear it.
func ExpiredSessionCookie(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
}
