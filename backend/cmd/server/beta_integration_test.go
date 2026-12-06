//go:build integration

package main

// Setup, the admin app's settings and the keys against a real PostgreSQL,
// each on a schema of its own (keysDatabase).

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/setup"
	"github.com/jackc/pgx/v5/pgxpool"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func newUser(t *testing.T, pool *pgxpool.Pool, address string) string {
	t.Helper()
	u, _, err := auth.NewPostgresStore(pool).CreateUserWithPrimaryAccount(context.Background(), auth.MailAccount{
		IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: address,
		IMAPSecretEncrypted: []byte("sealed"),
	})
	if err != nil {
		t.Fatalf("create %s: %v", address, err)
	}
	return u.ID
}

// Two setups claiming the first administrator at once, through the database:
// one wins, the other is told setup is past that.
func TestBeta_Integration_SetupClaim(t *testing.T) {
	pool := keysDatabase(t)
	ctx := context.Background()
	store := &setup.PostgresStore{Pool: pool}
	s, err := setup.Start(ctx, store, t.TempDir(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Needed() {
		t.Fatal("a fresh database has no setup")
	}
	st, ok, err := store.Load(ctx)
	if err != nil || !ok || st.Step != setup.StepCode || len(st.CodeHash) != 32 {
		t.Fatalf("state = %+v, %v, %v", st, ok, err)
	}
	if moved, err := store.Advance(ctx, []string{setup.StepCode, setup.StepServer}, setup.StepAdministrator, setup.ServerBundled); err != nil || !moved {
		t.Fatalf("advance = %v, %v", moved, err)
	}

	ids := []string{newUser(t, pool, "alice@example.org"), newUser(t, pool, "bob@example.org"), newUser(t, pool, "carol@example.org")}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = store.Claim(ctx, id)
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, setup.ErrDone):
			t.Errorf("claim: %v", err)
		}
	}
	var admins int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE is_administrator`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if won != 1 || admins != 1 {
		t.Fatalf("%d claims won, %d administrators", won, admins)
	}
	if st, _, err := store.Load(ctx); err != nil || st.Step != setup.StepSignIn || st.Server != setup.ServerBundled {
		t.Fatalf("state = %+v, %v", st, err)
	}
	if err := store.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _, err := store.Load(ctx); err != nil || st.Step != setup.StepDone || st.CodeHash != nil {
		t.Fatalf("finished = %+v, %v", st, err)
	}
}

// An install that has people when this version first starts never shows
// setup.
func TestBeta_Integration_ExistingInstall(t *testing.T) {
	pool := keysDatabase(t)
	newUser(t, pool, "alice@example.org")
	s, err := setup.Start(context.Background(), &setup.PostgresStore{Pool: pool}, t.TempDir(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if s.Needed() {
		t.Fatal("an existing install shows setup")
	}
	st, err := s.State(context.Background())
	if err != nil || st.Step != setup.StepDone {
		t.Fatalf("state = %+v, %v", st, err)
	}
}

// Settings in the table, the password sealed by the keyset; a settings
// change is a valid activity entry; rotating from the admin app reseals it
// and dates the new key.
func TestBeta_Integration_SettingsAndKeys(t *testing.T) {
	pool := keysDatabase(t)
	ctx := context.Background()
	path, _, _ := initKeyset(t)
	keyring := loadKeyring(t, path)
	cfg, err := config.Parse([]byte(`webmail: "https://mail.example.com"`))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(cfg, keyring)
	if err := store.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	userID := newUser(t, pool, "alice@example.org")
	const secret = "system-secret-4"
	if _, err := store.Put(ctx, "systemMail", []byte(`{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"`+secret+`"}`), userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(ctx, "signIn", []byte(`{"allow":["example.org"],"block":[]}`), userID); err != nil {
		t.Fatal(err)
	}
	var value string
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT value::text, sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&value, &sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(value, secret) || strings.Contains(string(sealed), secret) {
		t.Fatalf("the password is in the clear: %s", value)
	}
	if err := auth.NewAdminActivityLog(pool).RecordAdminActivity(ctx, userID, "settings.systemMail", ""); err != nil {
		t.Fatalf("activity: %v", err)
	}

	// Read again as after a restart.
	again := settings.NewStore(cfg, keyring)
	if err := again.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if got, err := again.SystemMailPassword(); err != nil || got != secret {
		t.Fatalf("password = %q, %v", got, err)
	}
	if !cfg.SignInAllowed("bob@example.org") || cfg.SignInAllowed("bob@example.com") {
		t.Error("signIn isn't in force")
	}

	keys := &keyManager{path: path, keyring: keyring, pool: pool, logger: quiet, jobs: ctx}
	before, err := keys.List(ctx)
	if err != nil || len(before) != 2 {
		t.Fatalf("keys = %+v, %v", before, err)
	}
	id, err := keys.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for keys.Resealing() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if keys.Resealing() {
		t.Fatal("resealing didn't end")
	}
	after, err := keys.List(ctx)
	if err != nil || len(after) != 3 {
		t.Fatalf("keys = %+v, %v", after, err)
	}
	for _, k := range after {
		if k.CreatedAt.IsZero() || k.Active != (k.ID == id) {
			t.Errorf("key %+v", k)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if got := keyring.KeyIDOf(sealed); got != id {
		t.Errorf("the password is sealed by %s, want %s", got, id)
	}
	// The file holds the new key, for the next start.
	if k := loadKeyring(t, path); secrets.FormatKeyID(k.PrimaryID()) != id {
		t.Errorf("the file's primary = %d, want %s", k.PrimaryID(), id)
	}
	if got, err := again.SystemMailPassword(); err != nil || got != secret {
		t.Fatalf("password after rotating = %q, %v", got, err)
	}
}
