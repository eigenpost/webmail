package push

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestVAPIDKeysRoundTrip(t *testing.T) {
	t.Parallel()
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

// The pair goes to the Web Push library as base64url: the stored key, as the
// browser was given it, must be what it signs with.
func TestVAPIDKeysLibraryForm(t *testing.T) {
	t.Parallel()
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := k.PrivateBytes()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseKeys(priv, k.Public)
	if err != nil {
		t.Fatal(err)
	}
	for _, keys := range []*Keys{k, back} {
		gotPriv, err := base64.RawURLEncoding.DecodeString(keys.vapidPrivate)
		if err != nil || !bytes.Equal(gotPriv, priv) {
			t.Fatalf("library private key: %v", err)
		}
		if keys.vapidPublic != k.PublicKeyString() {
			t.Fatalf("library public key %q, want %q", keys.vapidPublic, k.PublicKeyString())
		}
	}
}
