package auth

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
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

func TestEncryptorRoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"typical secret", []byte("s3cr3t-p@ssw0rd")},
		{"empty plaintext", []byte("")},
		{"long plaintext", bytes.Repeat([]byte("x"), 4096)},
	}

	key := testKey(t)
	enc, err := NewEncryptor(key)
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ciphertext, err := enc.Encrypt(tc.plaintext)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			if bytes.Contains(ciphertext, tc.plaintext) && len(tc.plaintext) > 0 {
				t.Fatalf("ciphertext must not contain the plaintext verbatim")
			}

			decrypted, err := enc.Decrypt(ciphertext)
			if err != nil {
				t.Fatalf("Decrypt: %v", err)
			}
			if !bytes.Equal(decrypted, tc.plaintext) {
				t.Fatalf("round trip mismatch: got %q, want %q", decrypted, tc.plaintext)
			}
		})
	}
}

func TestEncryptorWrongKeyFails(t *testing.T) {
	enc1, err := NewEncryptor(testKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	enc2, err := NewEncryptor(testKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}

	ciphertext, err := enc1.Encrypt([]byte("hunter2"))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	if _, err := enc2.Decrypt(ciphertext); err == nil {
		t.Fatalf("Decrypt with wrong key: got nil error, want failure")
	}
}

func TestEncryptorRejectsMalformedCiphertext(t *testing.T) {
	enc, err := NewEncryptor(testKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}

	if _, err := enc.Decrypt([]byte("short")); err == nil {
		t.Fatalf("Decrypt with too-short ciphertext: got nil error, want failure")
	}
}

func TestNewEncryptorRejectsWrongKeyLength(t *testing.T) {
	if _, err := NewEncryptor([]byte("too-short")); err == nil {
		t.Fatalf("NewEncryptor with short key: got nil error, want failure")
	}
}

func TestNewEncryptorFromEnv(t *testing.T) {
	t.Run("missing env var", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, "")
		if _, err := NewEncryptorFromEnv(); err == nil {
			t.Fatalf("NewEncryptorFromEnv with unset key: got nil error, want failure")
		}
	})

	t.Run("valid base64 key", func(t *testing.T) {
		key := testKey(t)
		t.Setenv(masterKeyEnvVar, base64.StdEncoding.EncodeToString(key))

		enc, err := NewEncryptorFromEnv()
		if err != nil {
			t.Fatalf("NewEncryptorFromEnv: %v", err)
		}

		ciphertext, err := enc.Encrypt([]byte("payload"))
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		plaintext, err := enc.Decrypt(ciphertext)
		if err != nil {
			t.Fatalf("Decrypt: %v", err)
		}
		if string(plaintext) != "payload" {
			t.Fatalf("got %q, want %q", plaintext, "payload")
		}
	})

	t.Run("invalid base64", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, "not-valid-base64!!")
		if _, err := NewEncryptorFromEnv(); err == nil {
			t.Fatalf("NewEncryptorFromEnv with invalid base64: got nil error, want failure")
		}
	})

	t.Run("wrong decoded length", func(t *testing.T) {
		t.Setenv(masterKeyEnvVar, base64.StdEncoding.EncodeToString([]byte("too-short-key")))
		if _, err := NewEncryptorFromEnv(); err == nil {
			t.Fatalf("NewEncryptorFromEnv with wrong-length key: got nil error, want failure")
		}
	})
}
