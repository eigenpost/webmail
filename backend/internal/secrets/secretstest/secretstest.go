// Package secretstest builds keyrings for tests. Nothing here is a real key:
// keyrings are generated fresh in memory, apart from Fixed's, whose key is a
// published test-only constant.
package secretstest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/tink-crypto/tink-go/v2/aead/aesgcm"
	"github.com/tink-crypto/tink-go/v2/insecuresecretdataaccess"
	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/secretdata"
)

// Keyring is a keyring with one fresh primary key.
func Keyring(t testing.TB) *secrets.Keyring {
	t.Helper()
	h, err := secrets.Generate()
	if err != nil {
		t.Fatalf("secretstest: generate keyset: %v", err)
	}
	k, err := secrets.New(h)
	if err != nil {
		t.Fatalf("secretstest: keyring: %v", err)
	}
	return k
}

// WithMasterKey is the keyring `keys init` would build from master: master as
// a RAW key and a fresh primary.
func WithMasterKey(t testing.TB, master []byte) *secrets.Keyring {
	t.Helper()
	h, _, _, err := secrets.InitKeyset(master)
	if err != nil {
		t.Fatalf("secretstest: init keyset: %v", err)
	}
	k, err := secrets.New(h)
	if err != nil {
		t.Fatalf("secretstest: keyring: %v", err)
	}
	return k
}

// MasterKey is a random 32-byte key for test use only.
func MasterKey(t testing.TB) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatalf("secretstest: master key: %v", err)
	}
	return k
}

// LegacySeal seals plaintext the way values were stored before the keyset:
// AES-256-GCM under master, the 12-byte nonce in front, no associated data.
func LegacySeal(t testing.TB, master, plaintext []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(master)
	if err != nil {
		t.Fatalf("secretstest: legacy seal: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("secretstest: legacy seal: %v", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("secretstest: legacy seal: %v", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, nil)
}

// testOnlyKeyID and testOnlyKeyByte make Fixed's key. They are not secret:
// the key exists so tests sharing a database that outlives one run open what
// an earlier run sealed.
const (
	testOnlyKeyID   = 7
	testOnlyKeyByte = 7
)

// Fixed is a keyring whose one key is always the same test-only key.
func Fixed(t testing.TB) *secrets.Keyring {
	t.Helper()
	p, err := aesgcm.NewParameters(aesgcm.ParametersOpts{KeySizeInBytes: 32, IVSizeInBytes: 12, TagSizeInBytes: 16, Variant: aesgcm.VariantTink})
	if err != nil {
		t.Fatalf("secretstest: parameters: %v", err)
	}
	raw := secretdata.NewBytesFromData(bytes.Repeat([]byte{testOnlyKeyByte}, 32), insecuresecretdataaccess.Token{})
	key, err := aesgcm.NewKey(raw, testOnlyKeyID, p)
	if err != nil {
		t.Fatalf("secretstest: key: %v", err)
	}
	m := keyset.NewManager()
	id, err := m.AddKey(key)
	if err != nil {
		t.Fatalf("secretstest: add key: %v", err)
	}
	if err := m.SetPrimary(id); err != nil {
		t.Fatalf("secretstest: primary: %v", err)
	}
	h, err := m.Handle()
	if err != nil {
		t.Fatalf("secretstest: keyset: %v", err)
	}
	k, err := secrets.New(h)
	if err != nil {
		t.Fatalf("secretstest: keyring: %v", err)
	}
	return k
}
