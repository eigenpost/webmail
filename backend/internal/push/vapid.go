package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// vapidLifetime is how long a signed Authorization header stays valid. Push
// services refuse more than 24 hours; 12 leaves room for clock drift.
const vapidLifetime = 12 * time.Hour

// Keys is the install's VAPID key pair. Push services tie each subscription
// to the public key, so the pair must survive restarts: it's stored as the
// raw private scalar and the uncompressed public point.
type Keys struct {
	Private *ecdsa.PrivateKey
	// Public is the uncompressed P-256 point (65 bytes), the form browsers
	// take as applicationServerKey.
	Public []byte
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
	return &Keys{Private: priv, Public: pub}, nil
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

// Authorization builds the RFC 8292 header for a push to endpoint. subject
// is the webmail origin the device subscribed from, so the push service has
// a contact for this sender.
func (k *Keys) Authorization(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("push: endpoint: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", errors.New("push: endpoint has no origin")
	}
	header, err := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	if err != nil {
		return "", fmt.Errorf("push: jwt header: %w", err)
	}
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{u.Scheme + "://" + u.Host, now.Add(vapidLifetime).Unix(), subject})
	if err != nil {
		return "", fmt.Errorf("push: jwt claims: %w", err)
	}
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, k.Private, digest[:])
	if err != nil {
		return "", fmt.Errorf("push: sign jwt: %w", err)
	}
	// JWS wants r and s as two fixed 32-byte halves, not the ASN.1 form
	// Go's other signing helpers produce.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + enc.EncodeToString(sig) + ", k=" + k.PublicKeyString(), nil
}
