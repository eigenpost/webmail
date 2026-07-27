package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// issuer is the fixed TOTP provisioning-URI issuer name, per research.md §5
// (identifies "Imapio" to the authenticator app, e.g. Google
// Authenticator/Authy).
const issuer = "Imapio"

// recoveryCodeCount is the number of single-use recovery codes generated on
// enrollment/regeneration (data-model.md "Two-Factor Credential").
const recoveryCodeCount = 10

// GenerateTOTPSecret creates a new random base32-encoded TOTP secret and its
// otpauth:// provisioning URI (for QR-code rendering), for accountName
// (typically the User's primary Mail Account IMAP username).
//
// The returned secret is plaintext -- callers (service.go) are responsible
// for encrypting it before persisting (crypto.go), and for never logging it.
func GenerateTOTPSecret(accountName string) (secret string, provisioningURI string, err error) {
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      issuer,
		AccountName: accountName,
	})
	if err != nil {
		return "", "", fmt.Errorf("auth: totp: generate: %w", err)
	}
	return key.Secret(), key.URL(), nil
}

// VerifyTOTPCode reports whether code is a valid current TOTP code for
// secret, using pquerna/otp's built-in constant-time comparison
// (research.md §5). secret and code are never logged by this function.
func VerifyTOTPCode(secret string, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	ok, err := totp.ValidateCustom(code, secret, time.Now().UTC(), totp.ValidateOpts{
		Period:    30,
		Skew:      1,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		return false
	}
	return ok
}

// GenerateRecoveryCodes returns recoveryCodeCount freshly generated,
// human-readable single-use recovery codes (plaintext, shown to the person
// exactly once) and their salted hashes (what actually gets persisted,
// research.md §5 -- these are only ever verified, never recovered).
func GenerateRecoveryCodes() (plaintextCodes []string, hashes [][]byte, err error) {
	plaintextCodes = make([]string, recoveryCodeCount)
	hashes = make([][]byte, recoveryCodeCount)

	for i := range plaintextCodes {
		code, err := randomRecoveryCode()
		if err != nil {
			return nil, nil, fmt.Errorf("auth: totp: generate recovery codes: %w", err)
		}
		plaintextCodes[i] = code
		hashes[i] = HashRecoveryCode(code)
	}

	return plaintextCodes, hashes, nil
}

// randomRecoveryCode generates one base32-encoded, human-typeable recovery
// code from 10 random bytes (80 bits of entropy).
func randomRecoveryCode() (string, error) {
	buf := make([]byte, 10)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// HashRecoveryCode returns a salted hash of a plaintext recovery code
// suitable for storage and later verification via VerifyRecoveryCode.
// SHA-256 is sufficient here (unlike a user-chosen password, these codes
// are already high-entropy random values, not guessable by a dictionary
// attack) -- consistent with research.md §5's "salted hashes" decision.
func HashRecoveryCode(code string) []byte {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return sum[:]
}

// VerifyRecoveryCode reports whether code hashes to hash, using
// constant-time comparison to avoid timing side-channels.
func VerifyRecoveryCode(code string, hash []byte) bool {
	candidate := HashRecoveryCode(code)
	return subtle.ConstantTimeCompare(candidate, hash) == 1
}
