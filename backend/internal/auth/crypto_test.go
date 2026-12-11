package auth

import (
	"crypto/rand"
	"encoding/base64"
	"regexp"
	"testing"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	return key
}

// testTokens is a token signer with a fresh test-only key.
func testTokens(t *testing.T) *TokenSigner {
	t.Helper()
	tokens, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	return tokens
}

func TestNewTokenSignerRejectsWrongKeyLength(t *testing.T) {
	if _, err := NewTokenSigner([]byte("too-short")); err == nil {
		t.Fatalf("NewTokenSigner with short key: got nil error, want failure")
	}
}

func TestMasterKeyFromEnv(t *testing.T) {
	t.Run("missing env var", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, "")
		if _, err := MasterKeyFromEnv(); err == nil {
			t.Fatalf("MasterKeyFromEnv with unset key: got nil error, want failure")
		}
		if _, err := NewTokenSignerFromEnv(); err == nil {
			t.Fatalf("NewTokenSignerFromEnv with unset key: got nil error, want failure")
		}
	})

	t.Run("valid base64 key", func(t *testing.T) {
		key := testKey(t)
		t.Setenv(masterKeyEnvVar, base64.StdEncoding.EncodeToString(key))
		got, err := MasterKeyFromEnv()
		if err != nil {
			t.Fatalf("MasterKeyFromEnv: %v", err)
		}
		if string(got) != string(key) {
			t.Fatal("MasterKeyFromEnv returned another key")
		}
		if _, err := NewTokenSignerFromEnv(); err != nil {
			t.Fatalf("NewTokenSignerFromEnv: %v", err)
		}
	})

	t.Run("invalid base64", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, "not-valid-base64!!")
		if _, err := MasterKeyFromEnv(); err == nil {
			t.Fatalf("MasterKeyFromEnv with invalid base64: got nil error, want failure")
		}
	})

	t.Run("wrong decoded length", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, base64.StdEncoding.EncodeToString([]byte("too-short-key")))
		if _, err := MasterKeyFromEnv(); err == nil {
			t.Fatalf("MasterKeyFromEnv with wrong-length key: got nil error, want failure")
		}
	})
}

// The associated data is part of the stored format: changing it would make
// every stored secret unreadable, so it is pinned here as the contract
// spells it.
func TestSealedColumnAssociatedData(t *testing.T) {
	for _, tc := range []struct {
		got, want string
	}{
		{string(IMAPSecretColumn.AD("A")), "mail_accounts.imap_secret_encrypted:A"},
		{string(SMTPSecretColumn.AD("A")), "mail_accounts.smtp_secret_encrypted:A"},
		{string(SieveSecretColumn.AD("A")), "mail_accounts.sieve_secret_encrypted:A"},
		{string(ProviderGrantColumn.AD("A")), "mail_accounts.provider_grant_encrypted:A"},
		{string(IdentityRefreshColumn.AD("A")), "mail_accounts.identity_refresh_encrypted:A"},
		{string(TOTPSecretColumn.AD("U")), "two_factor_credentials.totp_secret_encrypted:U"},
		{string(PendingTOTPSecretColumn.AD("U")), "two_factor_credentials.pending_secret_encrypted:U"},
		{string(CalendarLinkPasswordColumn.AD("L")), "calendar_links.password_encrypted:L"},
		{string(grantAD("U")), "grant:U"},
	} {
		if tc.got != tc.want {
			t.Errorf("AD = %q, want %q", tc.got, tc.want)
		}
	}
	if n := len(SealedColumns()); n != 8 {
		t.Fatalf("SealedColumns() has %d columns, want 8", n)
	}
}

func TestNewRowID(t *testing.T) {
	v4 := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for range 100 {
		id, err := NewRowID()
		if err != nil {
			t.Fatal(err)
		}
		if !v4.MatchString(id) {
			t.Fatalf("NewRowID() = %q, not a version 4 UUID", id)
		}
		if seen[id] {
			t.Fatalf("NewRowID() repeated %q", id)
		}
		seen[id] = true
	}
}
