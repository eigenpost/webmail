package auth

import (
	"net/http"
	"testing"
	"time"
)

func TestGenerateSessionTokenUniquenessAndLength(t *testing.T) {
	const n = 1000
	seen := make(map[string]bool, n)

	for i := 0; i < n; i++ {
		token, err := GenerateSessionToken()
		if err != nil {
			t.Fatalf("GenerateSessionToken: %v", err)
		}
		if token == "" {
			t.Fatalf("token %d is empty", i)
		}
		// base64.RawURLEncoding of sessionTokenBytes (32) bytes: >=128 bits
		// of entropy (research.md §4) -- 32 raw bytes = 256 bits, so the
		// decoded length must be at least 16 bytes worth of encoded chars;
		// assert generously on the encoded string length instead of
		// decoding, since the exact encoding is an implementation detail.
		if len(token) < 32 {
			t.Fatalf("token %q looks too short to carry >=128 bits of entropy", token)
		}
		if seen[token] {
			t.Fatalf("duplicate token generated at iteration %d: %q", i, token)
		}
		seen[token] = true
	}
}

func TestNewSessionCookieAttributes(t *testing.T) {
	expires := time.Now().Add(time.Hour)
	cookie := NewSessionCookie("some-token", expires, true)

	if cookie.Name != SessionCookieName {
		t.Fatalf("cookie name = %q, want %q", cookie.Name, SessionCookieName)
	}
	if cookie.Value != "some-token" {
		t.Fatalf("cookie value = %q, want %q", cookie.Value, "some-token")
	}
	if !cookie.HttpOnly {
		t.Fatalf("cookie must be HttpOnly")
	}
	if !cookie.Secure {
		t.Fatalf("cookie must be Secure when secure=true")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie SameSite = %v, want Strict", cookie.SameSite)
	}
	if !cookie.Expires.Equal(expires) {
		t.Fatalf("cookie Expires = %v, want %v", cookie.Expires, expires)
	}
}

func TestNewSessionCookieInsecureForLocalDevelopment(t *testing.T) {
	cookie := NewSessionCookie("some-token", time.Now().Add(time.Hour), false)

	if cookie.Secure {
		t.Fatalf("cookie must not be Secure when secure=false, or a plain-HTTP browser silently discards it")
	}
}

func TestExpiredSessionCookieClearsToken(t *testing.T) {
	cookie := ExpiredSessionCookie(true)

	if cookie.Value != "" {
		t.Fatalf("expired cookie value = %q, want empty", cookie.Value)
	}
	if cookie.MaxAge >= 0 {
		t.Fatalf("expired cookie MaxAge = %d, want negative (delete immediately)", cookie.MaxAge)
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expired cookie must retain HttpOnly/Secure/SameSite=Strict attributes when secure=true")
	}
}
