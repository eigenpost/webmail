package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tink-crypto/tink-go/v2/keyset"
)

// legacySeal is how values were sealed before the keyset: AES-256-GCM under
// the master key, a random 12-byte nonce in front, no associated data. It is
// kept here, verbatim in effect, as the source of the legacy vector.
func legacySeal(t *testing.T, key, plaintext []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return gcm.Seal(nonce, nonce, plaintext, nil)
}

func masterKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func initKeyring(t *testing.T, master []byte) (*Keyring, uint32, uint32) {
	t.Helper()
	h, rawID, primaryID, err := InitKeyset(master)
	if err != nil {
		t.Fatal(err)
	}
	k, err := New(h)
	if err != nil {
		t.Fatal(err)
	}
	return k, rawID, primaryID
}

var imapColumn = Column{Table: "mail_accounts", Name: "imap_secret_encrypted", IDColumn: "id"}

func TestColumnAD(t *testing.T) {
	if got := string(imapColumn.AD("a1")); got != "mail_accounts.imap_secret_encrypted:a1" {
		t.Fatalf("AD = %q", got)
	}
	if got := imapColumn.String(); got != "mail_accounts.imap_secret_encrypted" {
		t.Fatalf("String = %q", got)
	}
}

// A value sealed the old way opens through the master key imported as RAW,
// whatever associated data the reader passes.
func TestVectorLegacyValueOpensThroughRawKey(t *testing.T) {
	master := masterKey(t)
	k, rawID, primaryID := initKeyring(t, master)
	if rawID == primaryID {
		t.Fatal("raw and primary share an ID")
	}
	if k.PrimaryID() != primaryID || !k.IsRaw(rawID) || k.IsRaw(primaryID) {
		t.Fatalf("primary %d raw %d: keyring says primary %d", primaryID, rawID, k.PrimaryID())
	}
	for _, plain := range [][]byte{[]byte("hunter2"), {}, bytes.Repeat([]byte("x"), 4096)} {
		legacy := legacySeal(t, master, plain)
		for _, ad := range [][]byte{nil, imapColumn.AD("a1"), []byte("anything")} {
			got, err := k.Open(legacy, ad)
			if err != nil {
				t.Fatalf("Open(legacy, %q): %v", ad, err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("Open(legacy) = %q, want %q", got, plain)
			}
		}
		if id := k.KeyIDOf(legacy); id != RawKeyID {
			t.Fatalf("KeyIDOf(legacy) = %q, want raw", id)
		}
	}
}

// A value sealed for one row doesn't open as another's.
func TestVectorBoundToItsRow(t *testing.T) {
	k, _, primaryID := initKeyring(t, masterKey(t))
	sealed, err := k.Seal([]byte("hunter2"), imapColumn.AD("A"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(sealed, imapColumn.AD("B")); !errors.Is(err, ErrOpen) {
		t.Fatalf("Open as B: err = %v, want ErrOpen", err)
	}
	other := Column{Table: "mail_accounts", Name: "smtp_secret_encrypted"}
	if _, err := k.Open(sealed, other.AD("A")); !errors.Is(err, ErrOpen) {
		t.Fatalf("Open as another column: err = %v, want ErrOpen", err)
	}
	// The RAW fallback must not open a prefixed value without its data.
	if _, err := k.Open(sealed, nil); !errors.Is(err, ErrOpen) {
		t.Fatalf("Open without data: err = %v, want ErrOpen", err)
	}
	got, err := k.Open(sealed, imapColumn.AD("A"))
	if err != nil || string(got) != "hunter2" {
		t.Fatalf("Open as A = %q, %v", got, err)
	}
	if id := k.KeyIDOf(sealed); id != FormatKeyID(primaryID) {
		t.Fatalf("KeyIDOf = %q, want %d", id, primaryID)
	}
}

func TestSealNeedsAssociatedData(t *testing.T) {
	k, _, _ := initKeyring(t, masterKey(t))
	if _, err := k.Seal([]byte("x"), nil); err == nil {
		t.Fatal("sealed without associated data")
	}
}

func TestOtherKeyringCannotOpen(t *testing.T) {
	a, _, _ := initKeyring(t, masterKey(t))
	b, _, _ := initKeyring(t, masterKey(t))
	sealed, err := a.Seal([]byte("hunter2"), imapColumn.AD("A"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(sealed, imapColumn.AD("A")); !errors.Is(err, ErrOpen) {
		t.Fatalf("err = %v, want ErrOpen", err)
	}
	if _, err := a.Open([]byte("short"), imapColumn.AD("A")); !errors.Is(err, ErrOpen) {
		t.Fatalf("short: err = %v, want ErrOpen", err)
	}
}

// After a new primary is added, values sealed by the old one still open, and
// new values carry the new ID.
func TestAddedPrimaryKeepsOldKeys(t *testing.T) {
	h, _, oldID, err := InitKeyset(masterKey(t))
	if err != nil {
		t.Fatal(err)
	}
	old, err := New(h)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := old.Seal([]byte("hunter2"), imapColumn.AD("A"))
	if err != nil {
		t.Fatal(err)
	}
	m := keyset.NewManagerFromHandle(h)
	newID, err := AddPrimary(m)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := m.Handle()
	if err != nil {
		t.Fatal(err)
	}
	k, err := New(h2)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := k.Open(sealed, imapColumn.AD("A")); err != nil || string(got) != "hunter2" {
		t.Fatalf("old value = %q, %v", got, err)
	}
	if k.KeyIDOf(sealed) != FormatKeyID(oldID) {
		t.Fatalf("KeyIDOf(old) = %s, want %d", k.KeyIDOf(sealed), oldID)
	}
	fresh, err := k.Seal([]byte("hunter2"), imapColumn.AD("A"))
	if err != nil {
		t.Fatal(err)
	}
	if k.KeyIDOf(fresh) != FormatKeyID(newID) {
		t.Fatalf("KeyIDOf(new) = %s, want %d", k.KeyIDOf(fresh), newID)
	}
}

func TestGenerateHasNoRawKey(t *testing.T) {
	h, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	k, err := New(h)
	if err != nil {
		t.Fatal(err)
	}
	if k.current.Load().raw != nil {
		t.Fatal("generated keyset has a raw key")
	}
	if _, err := k.Open(legacySeal(t, masterKey(t), []byte("x")), nil); !errors.Is(err, ErrOpen) {
		t.Fatalf("err = %v", err)
	}
}

func TestInitRejectsWrongKeyLength(t *testing.T) {
	if _, _, _, err := InitKeyset([]byte("short")); err == nil {
		t.Fatal("accepted a short master key")
	}
}

func TestKeyIDParse(t *testing.T) {
	if id, err := ParseKeyID("4294967295"); err != nil || id != 4294967295 {
		t.Fatalf("ParseKeyID = %d, %v", id, err)
	}
	for _, bad := range []string{"", "raw", "-1", "4294967296"} {
		if _, err := ParseKeyID(bad); err == nil {
			t.Fatalf("ParseKeyID(%q) succeeded", bad)
		}
	}
}

func TestKeysetFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keyset.json")
	master := masterKey(t)
	h, _, _, err := InitKeyset(master)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateFile(path, h); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if err := CreateFile(path, h); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second CreateFile: err = %v, want a refusal", err)
	}

	t.Setenv(KeysetFileEnvVar, path)
	k, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	legacy := legacySeal(t, master, []byte("hunter2"))
	if got, err := k.Open(legacy, imapColumn.AD("A")); err != nil || string(got) != "hunter2" {
		t.Fatalf("Open after reload = %q, %v", got, err)
	}

	m := keyset.NewManagerFromHandle(k.Handle())
	newID, err := AddPrimary(m)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := m.Handle()
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFile(path, h2); err != nil {
		t.Fatal(err)
	}
	k2, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if k2.PrimaryID() != newID {
		t.Fatalf("primary after replace = %d, want %d", k2.PrimaryID(), newID)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode after replace = %v, %v", info, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("replace left %d files behind", len(entries))
	}
}

func TestKeysetFileErrors(t *testing.T) {
	t.Run("not set", func(t *testing.T) {
		t.Setenv(KeysetFileEnvVar, "")
		_, err := FromEnv()
		if err == nil || !strings.Contains(err.Error(), KeysetFileEnvVar) {
			t.Fatalf("err = %v, want one naming %s", err, KeysetFileEnvVar)
		}
	})
	t.Run("missing", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "absent.json")
		t.Setenv(KeysetFileEnvVar, path)
		_, err := FromEnv()
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("err = %v", err)
		}
	})
	// The parser's error can quote the file; the file holds keys, so the
	// error must not repeat any of it.
	for name, content := range map[string]string{
		"not json":   "SECRET-MATERIAL-1234",
		"bad value":  `{"primaryKeyId": "SECRET-MATERIAL-1234"}`,
		"no keys":    `{"primaryKeyId": 1, "key": []}`,
		"wrong type": `{"primaryKeyId": 1, "key": [{"keyData": {"typeUrl": "SECRET-MATERIAL-1234", "value": "AAAA", "keyMaterialType": "SYMMETRIC"}, "status": "ENABLED", "keyId": 1, "outputPrefixType": "TINK"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "keyset.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadFile(path)
			if err == nil {
				t.Fatal("loaded an invalid keyset")
			}
			if strings.Contains(err.Error(), "SECRET-MATERIAL") {
				t.Fatalf("error repeats the file: %v", err)
			}
		})
	}
}

// Nothing that fails names the value it was given.
func TestErrorsNeverCarryValues(t *testing.T) {
	k, _, _ := initKeyring(t, masterKey(t))
	plain := []byte("PLAINTEXT-MARKER")
	sealed, err := k.Seal(plain, imapColumn.AD("A"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = k.Open(sealed, imapColumn.AD("B"))
	if err == nil {
		t.Fatal("opened as B")
	}
	for _, s := range []string{string(plain), string(sealed), "A", "B"} {
		if strings.Contains(err.Error(), s) {
			t.Fatalf("error %q contains %q", err, s)
		}
	}
}

// A replaced keyset seals with its new primary at once, and what the old
// primary sealed still opens.
func TestReplaceKeepsOldValues(t *testing.T) {
	h, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	k, err := New(h)
	if err != nil {
		t.Fatal(err)
	}
	ad := []byte("t.c:1")
	old, err := k.Seal([]byte("secret"), ad)
	if err != nil {
		t.Fatal(err)
	}
	oldPrimary := k.PrimaryID()
	m := keyset.NewManagerFromHandle(k.Handle())
	newPrimary, err := AddPrimary(m)
	if err != nil {
		t.Fatal(err)
	}
	next, err := m.Handle()
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Replace(next); err != nil {
		t.Fatal(err)
	}
	if k.PrimaryID() != newPrimary || newPrimary == oldPrimary {
		t.Fatalf("primary = %d, want the new %d", k.PrimaryID(), newPrimary)
	}
	if plain, err := k.Open(old, ad); err != nil || string(plain) != "secret" {
		t.Fatalf("old value: %q, %v", plain, err)
	}
	sealed, err := k.Seal([]byte("again"), ad)
	if err != nil {
		t.Fatal(err)
	}
	if got := k.KeyIDOf(sealed); got != FormatKeyID(newPrimary) {
		t.Fatalf("sealed by %s, want %d", got, newPrimary)
	}
}
