package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"time"
)

// SessionCookieName is the name of the cookie carrying a Session's Token
// (research.md §4).
const SessionCookieName = "imapio_session"

// DefaultSessionDuration is this package's chosen concrete session expiry
// default (data-model.md leaves the exact duration to tasks.md).
const DefaultSessionDuration = 30 * 24 * time.Hour

// sessionTokenBytes is chosen so the resulting base64-encoded token carries
// at least 128 bits of entropy (research.md §4); 32 raw bytes = 256 bits,
// comfortably over the minimum.
const sessionTokenBytes = 32

// GenerateSessionToken returns a new cryptographically random, URL-safe
// session token (crypto/rand, >=128 bits -- research.md §4). Never logged
// by any caller in this package.
func GenerateSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: session: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// NewSessionCookie builds the HttpOnly/Secure/SameSite=Lax cookie
// (research.md §4) carrying token, expiring at expiresAt.
func NewSessionCookie(token string, expiresAt time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}

// ExpiredSessionCookie builds a cookie that immediately clears any existing
// session cookie in the browser (used on Logout).
func ExpiredSessionCookie() *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}
