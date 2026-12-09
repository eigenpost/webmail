package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// AccessTokenTTL is how long a minted access token remains valid (see this
// file's package doc note in service.go/auth_handlers.go: short-lived,
// stateless, self-verifying, distinct from the much longer-lived session
// cookie -- the two-tier auth design this package now implements).
const AccessTokenTTL = 10 * time.Minute

// accessTokenHMACInfo is the domain-separation string used to derive a
// dedicated HMAC subkey from the master key, so signing access tokens never
// uses the master key itself, which also sealed stored secrets before the
// keyset existed (HMAC-SHA256(masterKey, accessTokenHMACInfo): domain
// separation by a fixed label, not a second independently-managed secret).
// A stored name kept from before the rename: changing it voids tokens in use.
const accessTokenHMACInfo = "imapio-access-token-v1"

// accessTokenSubkey derives the HMAC signing key for access tokens from
// masterKey, domain-separated from any other use of the same key via
// accessTokenHMACInfo.
func accessTokenSubkey(masterKey []byte) []byte {
	return hmacSHA256(masterKey, []byte(accessTokenHMACInfo))
}

// hmacSHA256 returns HMAC-SHA256(key, data). hash.Hash documents that Write
// never returns an error, so one would be a broken invariant: it panics
// rather than being dropped or threaded through callers that cannot fail.
func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	if _, err := mac.Write(data); err != nil {
		panic("auth: hash.Hash.Write returned an error: " + err.Error())
	}
	return mac.Sum(nil)
}

// AccessTokenClaims is the payload MintAccessToken/VerifyAccessToken embed
// in an access token -- deliberately minimal, mirroring auth.User's fields
// a downstream handler actually needs from request context (UserFromContext).
type AccessTokenClaims struct {
	UserID          string
	IsAdministrator bool
	ExpiresAt       time.Time
	// SecondFactorSetup means the User must set up a second factor before
	// anything but the factor routes.
	SecondFactorSetup bool
	// SignIn is the User's SignInSubject when the token was minted, so
	// every request can be checked against the sign-in lists without a
	// database query. It is the last field of the
	// payload, so it may contain the separator.
	SignIn string
}

// encodeAccessTokenPayload renders claims into the compact, deterministic
// form MintAccessToken signs and VerifyAccessToken parses back.
func encodeAccessTokenPayload(claims AccessTokenClaims) []byte {
	payload := claims.UserID + "|" + strconv.FormatBool(claims.IsAdministrator) + "|" + strconv.FormatInt(claims.ExpiresAt.Unix(), 10) + "|" + strconv.FormatBool(claims.SecondFactorSetup) + "|" + claims.SignIn
	return []byte(payload)
}

// MintAccessToken signs claims into an opaque, self-verifying bearer token:
// base64url(payload) + "." + base64url(HMAC-SHA256(subkey, payload)). Never
// logs the token, the master key, or the payload.
func (e *TokenSigner) MintAccessToken(claims AccessTokenClaims) (string, error) {
	payload := encodeAccessTokenPayload(claims)

	signature := hmacSHA256(e.subkey, payload)

	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// VerifyAccessToken verifies token's signature (constant-time comparison,
// matching this package's existing TOTP/recovery-code verification
// convention) and, if valid, parses its payload -- returning
// ErrInvalidAccessToken for any malformed/unsigned/tampered token, or
// ErrAccessTokenExpired if the signature checks out but claims.ExpiresAt is
// in the past relative to now. Both map to the same externally-visible 401,
// but are kept distinguishable in Go code per this package's existing
// errors.go taxonomy style.
func (e *TokenSigner) VerifyAccessToken(token string, now time.Time) (AccessTokenClaims, error) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	expectedSignature := hmacSHA256(e.subkey, payload)

	if len(signature) != len(expectedSignature) || subtle.ConstantTimeCompare(signature, expectedSignature) != 1 {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	claims, ok := parseAccessTokenPayload(string(payload))
	if !ok {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	if now.After(claims.ExpiresAt) {
		return AccessTokenClaims{}, ErrAccessTokenExpired
	}

	return claims, nil
}

// parseAccessTokenPayload reverses encodeAccessTokenPayload.
func parseAccessTokenPayload(payload string) (AccessTokenClaims, bool) {
	// A token minted before the SignIn or SecondFactorSetup field is
	// invalid: the client refreshes it through GET /auth/session, which
	// checks the lists and the second factor.
	parts := strings.SplitN(payload, "|", 5)
	if len(parts) != 5 {
		return AccessTokenClaims{}, false
	}

	userID := parts[0]
	if userID == "" {
		return AccessTokenClaims{}, false
	}

	isAdministrator, err := strconv.ParseBool(parts[1])
	if err != nil {
		return AccessTokenClaims{}, false
	}

	expiresAtUnix, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return AccessTokenClaims{}, false
	}

	setup, err := strconv.ParseBool(parts[3])
	if err != nil {
		return AccessTokenClaims{}, false
	}

	return AccessTokenClaims{
		UserID:            userID,
		IsAdministrator:   isAdministrator,
		ExpiresAt:         time.Unix(expiresAtUnix, 0),
		SecondFactorSetup: setup,
		SignIn:            parts[4],
	}, true
}
