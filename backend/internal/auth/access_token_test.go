package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAccessTokenRoundTrip(t *testing.T) {
	enc, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}

	now := time.Now()
	claims := AccessTokenClaims{
		UserID:          "user-1",
		IsAdministrator: true,
		ExpiresAt:       now.Add(AccessTokenTTL),
	}

	token, err := enc.MintAccessToken(claims)
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	if token == "" {
		t.Fatalf("MintAccessToken returned an empty token")
	}

	got, err := enc.VerifyAccessToken(token, now)
	if err != nil {
		t.Fatalf("VerifyAccessToken: %v", err)
	}
	if got.UserID != claims.UserID {
		t.Errorf("UserID = %q, want %q", got.UserID, claims.UserID)
	}
	if got.IsAdministrator != claims.IsAdministrator {
		t.Errorf("IsAdministrator = %v, want %v", got.IsAdministrator, claims.IsAdministrator)
	}
	// ExpiresAt is encoded as a Unix second timestamp (encodeAccessTokenPayload),
	// so round-tripping loses sub-second precision -- compare at
	// second resolution rather than requiring an exact time.Time match.
	if got.ExpiresAt.Unix() != claims.ExpiresAt.Unix() {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, claims.ExpiresAt)
	}
}

func TestAccessTokenExpired(t *testing.T) {
	enc, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}

	now := time.Now()
	claims := AccessTokenClaims{UserID: "user-1", ExpiresAt: now.Add(-time.Second)}

	token, err := enc.MintAccessToken(claims)
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	if _, err := enc.VerifyAccessToken(token, now); !errors.Is(err, ErrAccessTokenExpired) {
		t.Fatalf("VerifyAccessToken(expired) error = %v, want ErrAccessTokenExpired", err)
	}
}

func TestAccessTokenTamperedSignatureRejected(t *testing.T) {
	enc, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}

	now := time.Now()
	token, err := enc.MintAccessToken(AccessTokenClaims{UserID: "user-1", ExpiresAt: now.Add(AccessTokenTTL)})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	tampered := flipSignatureByte(t, token)

	if _, err := enc.VerifyAccessToken(tampered, now); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatalf("VerifyAccessToken(tampered) error = %v, want ErrInvalidAccessToken", err)
	}
}

func TestAccessTokenMalformedRejected(t *testing.T) {
	enc, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}

	tests := []struct {
		name  string
		token string
	}{
		{"no separator", "not-a-valid-token-at-all"},
		{"empty string", ""},
		{"garbage base64 payload", "!!!not-base64!!!.alsoinvalid"},
		{"too many separators handled as payload/signature only", "a.b.c"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := enc.VerifyAccessToken(tc.token, time.Now()); !errors.Is(err, ErrInvalidAccessToken) {
				t.Fatalf("VerifyAccessToken(%q) error = %v, want ErrInvalidAccessToken", tc.token, err)
			}
		})
	}
}

func TestAccessTokenWrongKeyRejected(t *testing.T) {
	enc1, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	enc2, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}

	now := time.Now()
	token, err := enc1.MintAccessToken(AccessTokenClaims{UserID: "user-1", ExpiresAt: now.Add(AccessTokenTTL)})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	if _, err := enc2.VerifyAccessToken(token, now); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatalf("VerifyAccessToken with wrong key: error = %v, want ErrInvalidAccessToken", err)
	}
}

// flipSignatureByte decodes token's base64url signature segment, flips one
// bit in the first decoded byte (guaranteed to affect the real signature
// value, unlike naively mutating the encoded string's trailing character,
// which may only touch base64 padding bits that decode to the same byte),
// then re-encodes -- producing a same-length but genuinely invalid
// signature to exercise VerifyAccessToken's tampered-signature rejection
// path distinctly from its malformed-input path.
func flipSignatureByte(t *testing.T, token string) string {
	t.Helper()

	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		t.Fatalf("token %q has no signature segment to tamper with", token)
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	sig[0] ^= 0xFF

	return parts[0] + "." + base64.RawURLEncoding.EncodeToString(sig)
}
