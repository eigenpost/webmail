package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
)

// withMasterKey sets EIGENPOST_MASTER_KEY to a fresh test-only key and returns it.
func withMasterKey(t *testing.T) []byte {
	t.Helper()
	master := secretstest.MasterKey(t)
	t.Setenv("EIGENPOST_MASTER_KEY", base64.StdEncoding.EncodeToString(master))
	return master
}

// keyIDs reads "raw <id>" and "primary <id>" lines.
func keyIDs(t *testing.T, out string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for line := range strings.Lines(out) {
		name, id, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			t.Fatalf("unexpected output line %q", line)
		}
		ids[name] = id
	}
	return ids
}

func TestKeysInit(t *testing.T) {
	master := withMasterKey(t)
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	ids := keyIDs(t, stdout.String())
	if ids["raw"] == "" || ids["primary"] == "" || ids["raw"] == ids["primary"] {
		t.Fatalf("output = %q", stdout.String())
	}

	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.FormatKeyID(k.PrimaryID()) != ids["primary"] {
		t.Fatalf("primary = %d, output said %s", k.PrimaryID(), ids["primary"])
	}
	legacy := secretstest.LegacySeal(t, master, []byte("hunter2"))
	if got, err := k.Open(legacy, auth.IMAPSecretColumn.AD("a1")); err != nil || string(got) != "hunter2" {
		t.Fatalf("legacy value = %q, %v", got, err)
	}

	// The file may hold the only copy of a key: init never overwrites it.
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("second init exit %d, want 1", code)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("second init changed the file")
	}
	if !strings.Contains(stderr.String(), "already exists") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestKeysInitNeedsMasterKey(t *testing.T) {
	t.Setenv("EIGENPOST_MASTER_KEY", "")
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a keyset was written without a master key: %v", err)
	}
}

func TestKeysAdd(t *testing.T) {
	master := withMasterKey(t)
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("init exit %d: %s", code, stderr.String())
	}
	first := keyIDs(t, stdout.String())
	before, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := before.Seal([]byte("hunter2"), auth.IMAPSecretColumn.AD("a1"))
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(secrets.KeysetFileEnvVar, path)
	stdout.Reset()
	if code := runKeysCommand([]string{"add"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add exit %d: %s", code, stderr.String())
	}
	added := keyIDs(t, stdout.String())["primary"]
	if added == "" || added == first["primary"] {
		t.Fatalf("add output = %q", stdout.String())
	}
	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.FormatKeyID(k.PrimaryID()) != added {
		t.Fatalf("primary = %d, want %s", k.PrimaryID(), added)
	}
	// The old keys stay for reading.
	if got, err := k.Open(sealed, auth.IMAPSecretColumn.AD("a1")); err != nil || string(got) != "hunter2" {
		t.Fatalf("old primary's value = %q, %v", got, err)
	}
	if got, err := k.Open(secretstest.LegacySeal(t, master, []byte("hunter2")), nil); err != nil || string(got) != "hunter2" {
		t.Fatalf("legacy value = %q, %v", got, err)
	}
}

func TestKeysUsage(t *testing.T) {
	t.Setenv(secrets.KeysetFileEnvVar, "")
	for _, args := range [][]string{
		{},
		{"nope"},
		{"init"},
		{"init", "--out"},
		{"add", "extra"},
		{"rotate", "extra"},
		{"retire"},
	} {
		var stdout, stderr bytes.Buffer
		if code := runKeysCommand(args, &stdout, &stderr); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "usage") {
			t.Errorf("%q: stderr = %q", args, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"add"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), secrets.KeysetFileEnvVar) {
		t.Errorf("add without a keyset: exit %d, %q", code, stderr.String())
	}
}

func TestSealedColumnsCoverEverySecret(t *testing.T) {
	want := map[string]bool{
		"mail_accounts.imap_secret_encrypted":             true,
		"mail_accounts.smtp_secret_encrypted":             true,
		"mail_accounts.sieve_secret_encrypted":            true,
		"mail_accounts.provider_grant_encrypted":          true,
		"mail_accounts.identity_refresh_encrypted":        true,
		"two_factor_credentials.totp_secret_encrypted":    true,
		"two_factor_credentials.pending_secret_encrypted": true,
		"push_keys.private_key_encrypted":                 true,
		"provider_settings.secret_sealed":                 true,
		"operator_settings.sealed":                        true,
		"operator_settings.invitations_sealed":            true,
		"import_mailboxes.password_sealed":                true,
		"calendar_links.password_encrypted":               true,
	}
	cols := sealedColumns()
	if len(cols) != len(want) {
		t.Fatalf("%d columns, want %d", len(cols), len(want))
	}
	for _, c := range cols {
		if !want[c.String()] {
			t.Errorf("unexpected column %s", c)
		}
	}
	if got := string(push.PrivateKeyColumn.AD("1")); got != "push_keys.private_key_encrypted:1" {
		t.Errorf("push AD = %q", got)
	}
}
