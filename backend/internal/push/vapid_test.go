package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestVAPIDKeysRoundTrip(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Public) != 65 || k.Public[0] != 4 {
		t.Fatalf("public key not an uncompressed point: %x", k.Public)
	}
	priv, err := k.PrivateBytes()
	if err != nil {
		t.Fatal(err)
	}
	if len(priv) != 32 {
		t.Fatalf("private key %d bytes", len(priv))
	}
	back, err := ParseKeys(priv, k.Public)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.Public, k.Public) || !back.Private.Equal(k.Private) {
		t.Fatal("parsed keys differ")
	}
	got, err := base64.RawURLEncoding.DecodeString(k.PublicKeyString())
	if err != nil || !bytes.Equal(got, k.Public) {
		t.Fatalf("public key string: %v", err)
	}

	other, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKeys(priv, other.Public); err == nil {
		t.Fatal("mismatched public key accepted")
	}
	if _, err := ParseKeys(priv[:31], nil); err == nil {
		t.Fatal("short private key accepted")
	}
}

func TestVAPIDAuthorization(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	h, err := k.Authorization("https://push.example.com:8443/send/abc?x=1", "https://mail.example.org", now)
	if err != nil {
		t.Fatal(err)
	}
	rest, ok := strings.CutPrefix(h, "vapid t=")
	if !ok {
		t.Fatalf("header %q", h)
	}
	jwt, pub, ok := strings.Cut(rest, ", k=")
	if !ok || pub != k.PublicKeyString() {
		t.Fatalf("header %q", h)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", jwt)
	}
	dec := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	var header map[string]string
	if err := json.Unmarshal(dec(parts[0]), &header); err != nil {
		t.Fatal(err)
	}
	if header["typ"] != "JWT" || header["alg"] != "ES256" {
		t.Fatalf("header %v", header)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(dec(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://push.example.com:8443" {
		t.Errorf("aud = %q", claims.Aud)
	}
	if claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Errorf("exp = %d", claims.Exp)
	}
	if claims.Sub != "https://mail.example.org" {
		t.Errorf("sub = %q", claims.Sub)
	}

	sig := dec(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature %d bytes, want raw r||s", len(sig))
	}
	pk, err := ecdsa.ParseUncompressedPublicKey(k.Private.Curve, dec(pub))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(pk, digest[:], r, s) {
		t.Fatal("signature doesn't verify")
	}
}

func TestVAPIDAuthorizationBadEndpoint(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	for _, ep := range []string{"", "not a url", "/relative", "://x"} {
		if _, err := k.Authorization(ep, "https://mail.example.org", time.Now()); err == nil {
			t.Errorf("%q accepted", ep)
		}
	}
}
