package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

func TestGenerateTOTPSecretProducesProvisioningURI(t *testing.T) {
	secret, uri, err := GenerateTOTPSecret("alice@example.com")
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if secret == "" {
		t.Fatalf("expected non-empty secret")
	}
	if !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Fatalf("provisioning URI %q does not look like an otpauth:// TOTP URI", uri)
	}
	if !strings.Contains(uri, "Eigenpost") {
		t.Fatalf("provisioning URI %q missing issuer", uri)
	}
}

func TestVerifyTOTPCode(t *testing.T) {
	secret, _, err := GenerateTOTPSecret("bob@example.com")
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}

	validCode, err := totp.GenerateCodeCustom(secret, time.Now().UTC(), totp.ValidateOpts{
		Period:    30,
		Skew:      1,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		t.Fatalf("generate code: %v", err)
	}

	tests := []struct {
		name string
		code string
		want bool
	}{
		{"valid code", validCode, true},
		{"wrong code", "000000", false},
		{"empty code", "", false},
		{"garbage code", "not-a-code", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Both "000000" and the valid code could theoretically
			// collide; guard against that flake for the wrong-code case.
			if tc.name == "wrong code" && tc.code == validCode {
				t.Skip("generated valid code collided with the wrong-code fixture")
			}
			if got := VerifyTOTPCode(secret, tc.code); got != tc.want {
				t.Fatalf("VerifyTOTPCode(%q) = %v, want %v", tc.code, got, tc.want)
			}
		})
	}
}

func TestGenerateRecoveryCodes(t *testing.T) {
	codes, hashes, err := GenerateRecoveryCodes()
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if len(codes) != recoveryCodeCount || len(hashes) != recoveryCodeCount {
		t.Fatalf("got %d codes / %d hashes, want %d each", len(codes), len(hashes), recoveryCodeCount)
	}

	seen := make(map[string]bool)
	for i, code := range codes {
		if code == "" {
			t.Fatalf("code %d is empty", i)
		}
		if seen[code] {
			t.Fatalf("duplicate recovery code generated: %q", code)
		}
		seen[code] = true

		if !VerifyRecoveryCode(code, hashes[i]) {
			t.Fatalf("VerifyRecoveryCode: code %d did not verify against its own hash", i)
		}
		if VerifyRecoveryCode("wrong-code", hashes[i]) {
			t.Fatalf("VerifyRecoveryCode: unrelated code unexpectedly verified")
		}
	}
}

func TestVerifyRecoveryCodeCaseAndWhitespaceInsensitive(t *testing.T) {
	codes, hashes, err := GenerateRecoveryCodes()
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}

	code := codes[0]
	hash := hashes[0]

	if !VerifyRecoveryCode(strings.ToLower(code), hash) {
		t.Fatalf("VerifyRecoveryCode: lowercased code did not verify")
	}
	if !VerifyRecoveryCode("  "+code+"  ", hash) {
		t.Fatalf("VerifyRecoveryCode: whitespace-padded code did not verify")
	}
}
