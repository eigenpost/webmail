package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
)

// masterKeyEnvVar is the environment variable holding the base64-encoded
// 32-byte AES-256-GCM master key used to encrypt/decrypt every Mail
// Account/Two-Factor Credential secret this package persists (research.md
// §3).
const masterKeyEnvVar = "IMAPIO_MASTER_KEY"

// loadMasterKey reads and decodes IMAPIO_MASTER_KEY. It never logs the raw
// env var value, the decoded key, or any error text containing it -- only
// generic failure descriptions.
func loadMasterKey() ([]byte, error) {
	encoded := os.Getenv(masterKeyEnvVar)
	if encoded == "" {
		return nil, fmt.Errorf("auth: crypto: %s is not set", masterKeyEnvVar)
	}

	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: %s is not valid base64", masterKeyEnvVar)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("auth: crypto: %s must decode to exactly 32 bytes (AES-256), got %d", masterKeyEnvVar, len(key))
	}
	return key, nil
}

// Encryptor performs AES-256-GCM encryption/decryption using a single
// master key. Never logs the key, plaintext, or ciphertext (data-model.md's
// cross-entity invariant on Secret fields).
type Encryptor struct {
	key []byte
}

// NewEncryptor constructs an Encryptor using the 32-byte key provided
// directly (for tests / explicit wiring).
func NewEncryptor(key []byte) (*Encryptor, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("auth: crypto: key must be exactly 32 bytes (AES-256), got %d", len(key))
	}
	// Defensive copy so the caller mutating their slice afterward can't
	// affect this Encryptor.
	k := make([]byte, 32)
	copy(k, key)
	return &Encryptor{key: k}, nil
}

// NewEncryptorFromEnv constructs an Encryptor using the master key sourced
// from IMAPIO_MASTER_KEY (research.md §3).
func NewEncryptorFromEnv() (*Encryptor, error) {
	key, err := loadMasterKey()
	if err != nil {
		return nil, err
	}
	return NewEncryptor(key)
}

// Encrypt returns AES-256-GCM ciphertext for plaintext, with a fresh random
// nonce prepended to the output (so Decrypt is self-contained given only
// the returned bytes and the same key).
func (e *Encryptor) Encrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: encrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: encrypt: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("auth: crypto: encrypt: nonce generation failed: %w", err)
	}

	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt reverses Encrypt. Returns an error (never logging plaintext,
// ciphertext, or the key) if ciphertext is malformed, too short, or was
// sealed under a different key (i.e. wrong-key/tampered-data both surface
// as the same opaque failure, per standard AEAD practice).
func (e *Encryptor) Decrypt(ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: decrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: decrypt: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("auth: crypto: decrypt: ciphertext too short")
	}

	nonce, sealed := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: decrypt: authentication failed")
	}
	return plaintext, nil
}
