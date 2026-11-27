package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// Keys is the install's VAPID key pair. Push services tie each subscription
// to the public key, so the pair must survive restarts: it's stored as the
// raw private scalar and the uncompressed public point.
type Keys struct {
	Private *ecdsa.PrivateKey
	// Public is the uncompressed P-256 point (65 bytes), the form browsers
	// take as applicationServerKey.
	Public []byte

	// vapidPrivate and vapidPublic are the pair as the Web Push library
	// takes it: base64url of the private scalar and of the public point.
	vapidPrivate, vapidPublic string
}

// GenerateKeys makes a new P-256 key pair.
func GenerateKeys() (*Keys, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("push: generate vapid key: %w", err)
	}
	return keysFrom(priv)
}

// ParseKeys rebuilds the pair from the bytes PrivateBytes and Public hold.
// A public key that doesn't belong to the private one is an error, since
// it would make every push fail its signature check.
func ParseKeys(private, public []byte) (*Keys, error) {
	priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), private)
	if err != nil {
		return nil, fmt.Errorf("push: parse vapid private key: %w", err)
	}
	k, err := keysFrom(priv)
	if err != nil {
		return nil, err
	}
	if public != nil && !bytes.Equal(public, k.Public) {
		return nil, errors.New("push: vapid public key doesn't match the private key")
	}
	return k, nil
}

func keysFrom(priv *ecdsa.PrivateKey) (*Keys, error) {
	pub, err := priv.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("push: vapid public key: %w", err)
	}
	scalar, err := priv.Bytes()
	if err != nil {
		return nil, fmt.Errorf("push: vapid private key: %w", err)
	}
	enc := base64.RawURLEncoding
	return &Keys{Private: priv, Public: pub, vapidPrivate: enc.EncodeToString(scalar), vapidPublic: enc.EncodeToString(pub)}, nil
}

// PrivateBytes is the raw 32-byte private scalar, for storing encrypted.
func (k *Keys) PrivateBytes() ([]byte, error) {
	b, err := k.Private.Bytes()
	if err != nil {
		return nil, fmt.Errorf("push: vapid private key: %w", err)
	}
	return b, nil
}

// PublicKeyString is the public key as browsers expect it from the server:
// base64url without padding.
func (k *Keys) PublicKeyString() string {
	return base64.RawURLEncoding.EncodeToString(k.Public)
}
