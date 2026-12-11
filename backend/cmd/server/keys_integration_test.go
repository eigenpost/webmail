//go:build integration

package main

// Key rotation against a real PostgreSQL named by EIGENPOST_TEST_DATABASE_URL.
// Each test gets a schema of its own with the migrations applied, because
// rotate and retire read whole tables and other packages' tests share the
// database at the same time.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/importer"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// keysDatabase is a pool on a fresh, migrated schema, dropped afterwards.
func keysDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a PostgreSQL to run the key rotation tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	schema := "keys_test_" + hex.EncodeToString(suffix)
	admin, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
		if err := admin.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	// public stays on the path for the extensions the migrations use.
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v (%d files)", err, len(files))
	}
	slices.Sort(files)
	for _, f := range files {
		sql, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

// legacyData stores what an install had before the keyset: every sealed
// column filled, sealed by master alone. The one exception is the password an
// import gave a mailbox: imports came after the keyset, so that value is only
// ever sealed by the keyring's primary. It returns the account ids.
type legacyData struct {
	accountIDs []string
	userID     string
	passwords  map[string]string // account id -> IMAP password
	// providerUserID and providerAccountID are a provider account's, whose
	// sealed value is its grant.
	providerUserID, providerAccountID string
	// importAddress is the mailbox an import holds a password for.
	importAddress string
	// identityUserID and identityAccountID are an eigenpost account's, whose
	// sealed value is its refresh token.
	identityUserID, identityAccountID string
}

// identityRefresh is the refresh token the eigenpost account holds.
const identityRefresh = "eprt_legacy-refresh"

// importPassword is the password the import holds for importAddress.
const importPassword = "import-secret"

func storeLegacyData(t *testing.T, pool *pgxpool.Pool, keyring *secrets.Keyring, master []byte, accounts int, imapHost string, imapPort int, imapUser, imapPass string) legacyData {
	t.Helper()
	ctx := context.Background()
	store := auth.NewPostgresStore(pool)
	seal := func(plain string) []byte { return secretstest.LegacySeal(t, master, []byte(plain)) }
	d := legacyData{passwords: map[string]string{}}
	for i := range accounts {
		host, user, pass := "imap.example.org", fmt.Sprintf("alice%d@example.org", i), fmt.Sprintf("hunter%d", i)
		port := 993
		mode := imap.TLSModeTLS
		if i == 0 && imapHost != "" {
			host, user, pass, port, mode = imapHost, imapUser, imapPass, imapPort, imap.TLSModeNone
		}
		smtpHost, smtpPort, smtpMode := "smtp.example.org", 587, imap.TLSModeStartTLS
		sieveHost, sievePort := "sieve.example.org", 4190
		u, a, err := store.CreateUserWithPrimaryAccount(ctx, auth.MailAccount{
			IMAPHost: host, IMAPPort: port, IMAPTLSMode: mode, IMAPUsername: user,
			IMAPSecretEncrypted: seal(pass),
			SMTPHost:            &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpMode, SMTPUsername: &user,
			SMTPSecretEncrypted: seal(pass),
			SieveHost:           &sieveHost, SievePort: &sievePort, SieveTLSMode: &smtpMode, SieveUsername: &user,
			SieveSecretEncrypted: seal(pass),
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		d.accountIDs = append(d.accountIDs, a.ID)
		d.passwords[a.ID] = pass
		if i == 0 {
			d.userID = u.ID
			if err := store.UpsertTwoFactorCredential(ctx, auth.TwoFactorCredential{
				UserID: u.ID, TOTPSecretEncrypted: seal("totp-secret"), PendingSecretEncrypted: seal("pending-secret"),
			}); err != nil {
				t.Fatalf("two-factor: %v", err)
			}
		}
	}
	providerUser, providerAccount, err := store.CreateUserWithPrimaryAccount(ctx, auth.MailAccount{
		IMAPHost: "outlook.office365.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: "bob@example.net",
		SignInKind: auth.SignInMicrosoft, ProviderGrantEncrypted: seal("refresh-legacy"),
	})
	if err != nil {
		t.Fatalf("provider account: %v", err)
	}
	d.providerUserID, d.providerAccountID = providerUser.ID, providerAccount.ID
	if _, err := pool.Exec(ctx, `INSERT INTO push_keys (id, public_key, private_key_encrypted) VALUES (1, $1, $2)`,
		[]byte("public"), seal("vapid-private")); err != nil {
		t.Fatalf("push keys: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO provider_settings (provider, client_id, secret_sealed, tenant) VALUES ('microsoft', 'app-id', $1, 'common')`,
		seal("provider-secret")); err != nil {
		t.Fatalf("provider settings: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO operator_settings (key, value, sealed, invitations_sealed) VALUES ('systemMail', '{}', $1, $2)`,
		seal("system-mail-secret"), seal("invitation-mail-secret")); err != nil {
		t.Fatalf("operator settings: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO calendar_links (id, user_id, address, url, username, password_encrypted)
		VALUES ($1, $2, 'alice@example.net', 'https://dav.example.net/', 'alice@example.net', $3)`,
		calendarLinkID, d.userID, seal("calendar-link-password")); err != nil {
		t.Fatalf("calendar link: %v", err)
	}
	// Through the importer's own store, so the value is sealed the way an
	// import seals it.
	d.importAddress = "carol@example.org"
	if err := (&importer.Postgres{Pool: pool, Keyring: keyring}).SaveImportPassword(ctx, d.importAddress, importPassword); err != nil {
		t.Fatalf("import password: %v", err)
	}
	// Tokens came after the keyset too: a refresh token is sealed by the
	// primary with its own associated data, as the server seals it.
	identityID, err := auth.NewRowID()
	if err != nil {
		t.Fatal(err)
	}
	refresh, err := keyring.Seal([]byte(identityRefresh), auth.IdentityRefreshColumn.AD(identityID))
	if err != nil {
		t.Fatal(err)
	}
	identityUser, identityAccount, err := store.CreateUserWithPrimaryAccount(ctx, auth.MailAccount{
		ID: identityID, IMAPHost: "mail.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: "dave@example.org",
		SignInKind: auth.SignInEigenpost, IdentityRefreshEncrypted: refresh, IdentitySessionID: "legacy-session",
	})
	if err != nil {
		t.Fatalf("eigenpost account: %v", err)
	}
	d.identityUserID, d.identityAccountID = identityUser.ID, identityAccount.ID
	return d
}

// calendarLinkID is the one linked calendar account the legacy data holds.
const calendarLinkID = "7f2a3c1e-5b6d-4e8f-9a0b-1c2d3e4f5a6b"

// initKeyset runs `keys init` for master into a temporary file and points
// EIGENPOST_KEYSET_FILE at it.
func initKeyset(t *testing.T) (path string, master []byte, ids map[string]string) {
	t.Helper()
	master = withMasterKey(t)
	path = filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("init exit %d: %s", code, stderr.String())
	}
	t.Setenv(secrets.KeysetFileEnvVar, path)
	return path, master, keyIDs(t, stdout.String())
}

func loadKeyring(t *testing.T, path string) *secrets.Keyring {
	t.Helper()
	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func rotate(t *testing.T, ctx context.Context, pool *pgxpool.Pool, keyring *secrets.Keyring, batch int, afterBatch func()) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := keysRotate(ctx, pool, keyring, batch, &out, afterBatch)
	return out.String(), err
}

// counts reads "<column>: N re-sealed, M already current" for column.
func counts(t *testing.T, out string, column secrets.Column) (resealed, current int) {
	t.Helper()
	for line := range strings.Lines(out) {
		rest, ok := strings.CutPrefix(line, column.String()+": ")
		if !ok {
			continue
		}
		if _, err := fmt.Sscanf(rest, "%d re-sealed, %d already current", &resealed, &current); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		return resealed, current
	}
	t.Fatalf("no line for %s in %q", column, out)
	return 0, 0
}

// allOpen checks every stored secret opens with its row's associated data
// and is sealed by the primary key.
func allOpen(t *testing.T, pool *pgxpool.Pool, keyring *secrets.Keyring, d legacyData) {
	t.Helper()
	ctx := context.Background()
	primary := secrets.FormatKeyID(keyring.PrimaryID())
	check := func(label string, sealed, ad []byte, want string) {
		t.Helper()
		got, err := keyring.Open(sealed, ad)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", label, got, err, want)
		}
		if id := keyring.KeyIDOf(sealed); id != primary {
			t.Errorf("%s sealed by %s, want the primary %s", label, id, primary)
		}
	}
	store := auth.NewPostgresStore(pool)
	for _, id := range d.accountIDs {
		var owner string
		if err := pool.QueryRow(ctx, `SELECT owner_user_id::text FROM mail_accounts WHERE id = $1`, id).Scan(&owner); err != nil {
			t.Fatal(err)
		}
		a, err := store.GetMailAccount(ctx, owner, id)
		if err != nil {
			t.Fatal(err)
		}
		check("imap "+id, a.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(id), d.passwords[id])
		check("smtp "+id, a.SMTPSecretEncrypted, auth.SMTPSecretColumn.AD(id), d.passwords[id])
		check("sieve "+id, a.SieveSecretEncrypted, auth.SieveSecretColumn.AD(id), d.passwords[id])
	}
	providerAccount, err := store.GetMailAccount(ctx, d.providerUserID, d.providerAccountID)
	if err != nil {
		t.Fatal(err)
	}
	check("grant", providerAccount.ProviderGrantEncrypted, auth.ProviderGrantColumn.AD(providerAccount.ID), "refresh-legacy")
	identityAccount, err := store.GetMailAccount(ctx, d.identityUserID, d.identityAccountID)
	if err != nil {
		t.Fatal(err)
	}
	check("identity refresh", identityAccount.IdentityRefreshEncrypted, auth.IdentityRefreshColumn.AD(identityAccount.ID), identityRefresh)
	cred, ok, err := store.GetTwoFactorCredential(ctx, d.userID)
	if err != nil || !ok {
		t.Fatalf("two-factor: %v %v", ok, err)
	}
	check("totp", cred.TOTPSecretEncrypted, auth.TOTPSecretColumn.AD(d.userID), "totp-secret")
	check("pending", cred.PendingSecretEncrypted, auth.PendingTOTPSecretColumn.AD(d.userID), "pending-secret")
	var vapid []byte
	if err := pool.QueryRow(ctx, `SELECT private_key_encrypted FROM push_keys WHERE id = 1`).Scan(&vapid); err != nil {
		t.Fatal(err)
	}
	check("vapid", vapid, push.PrivateKeyColumn.AD("1"), "vapid-private")
	var providerSecret []byte
	if err := pool.QueryRow(ctx, `SELECT secret_sealed FROM provider_settings WHERE provider = 'microsoft'`).Scan(&providerSecret); err != nil {
		t.Fatal(err)
	}
	check("provider secret", providerSecret, provider.SecretColumn.AD("microsoft"), "provider-secret")
	var systemMail []byte
	if err := pool.QueryRow(ctx, `SELECT sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&systemMail); err != nil {
		t.Fatal(err)
	}
	check("system mail password", systemMail, settings.SealedColumn.AD("systemMail"), "system-mail-secret")
	var invitationMail []byte
	if err := pool.QueryRow(ctx, `SELECT invitations_sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&invitationMail); err != nil {
		t.Fatal(err)
	}
	check("invitation mail password", invitationMail, settings.InvitationsSealedColumn.AD("systemMail"), "invitation-mail-secret")
	var linkPassword []byte
	if err := pool.QueryRow(ctx, `SELECT password_encrypted FROM calendar_links WHERE id = $1`, calendarLinkID).Scan(&linkPassword); err != nil {
		t.Fatal(err)
	}
	check("calendar link password", linkPassword, auth.CalendarLinkPasswordColumn.AD(calendarLinkID), "calendar-link-password")
	var imported []byte
	if err := pool.QueryRow(ctx, `SELECT password_sealed FROM import_mailboxes WHERE address = $1`, d.importAddress).Scan(&imported); err != nil {
		t.Fatal(err)
	}
	check("import password", imported, importer.PasswordColumn.AD(d.importAddress), importPassword)
	got, ok, err := (&importer.Postgres{Pool: pool, Keyring: keyring}).ImportPassword(ctx, d.importAddress)
	if err != nil || !ok || got != importPassword {
		t.Errorf("import password through the importer = %q, %v, %v; want %q", got, ok, err, importPassword)
	}
}

// greenmail is the test IMAP server's login, when the suite has one.
func greenmail(t *testing.T) (host string, port int, user, pass string) {
	t.Helper()
	host, user, pass = os.Getenv("EIGENPOST_TEST_IMAP_HOST"), os.Getenv("EIGENPOST_TEST_IMAP_USER"), os.Getenv("EIGENPOST_TEST_IMAP_PASS")
	if host == "" {
		return "", 0, "", ""
	}
	port, err := strconv.Atoi(os.Getenv("EIGENPOST_TEST_IMAP_PORT"))
	if err != nil {
		t.Fatalf("EIGENPOST_TEST_IMAP_PORT: %v", err)
	}
	return host, port, user, pass
}

// After init, rotate and retiring the RAW key, every stored secret still
// opens and an account stored before the keyset still connects.
func TestKeys_Integration_RotateThenRetireRaw(t *testing.T) {
	pool := keysDatabase(t)
	path, master, ids := initKeyset(t)
	imapHost, imapPort, imapUser, imapPass := greenmail(t)
	d := storeLegacyData(t, pool, loadKeyring(t, path), master, 3, imapHost, imapPort, imapUser, imapPass)
	ctx := context.Background()

	// Retiring the RAW key while values still need it is refused, naming where.
	var out bytes.Buffer
	err := keysRetire(ctx, pool, path, loadKeyring(t, path), ids["raw"], &out)
	if err == nil || !strings.Contains(err.Error(), "mail_accounts.imap_secret_encrypted (3)") || !strings.Contains(err.Error(), "push_keys.private_key_encrypted (1)") {
		t.Fatalf("early retire: %v", err)
	}
	if !loadKeyring(t, path).IsRaw(mustKeyID(t, ids["raw"])) {
		t.Fatal("the refused retire removed the key")
	}

	keyring := loadKeyring(t, path)
	// An account stored before the keyset connects through it, unchanged.
	if imapHost != "" {
		connectAccount(t, pool, keyring, d, "the password stored before the keyset")
	} else {
		t.Log("EIGENPOST_TEST_IMAP_HOST not set: the connect checks are skipped")
	}
	report, err := rotate(t, ctx, pool, keyring, rotateBatch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r, c := counts(t, report, auth.IMAPSecretColumn); r != 3 || c != 0 {
		t.Fatalf("imap: %d re-sealed, %d current; report %q", r, c, report)
	}
	if r, _ := counts(t, report, push.PrivateKeyColumn); r != 1 {
		t.Fatalf("push: %d re-sealed; report %q", r, report)
	}
	for _, secret := range []string{"hunter0", "totp-secret", "vapid-private"} {
		if strings.Contains(report, secret) {
			t.Fatalf("report names a secret: %q", report)
		}
	}

	out.Reset()
	if err := keysRetire(ctx, pool, path, keyring, ids["raw"], &out); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "retired "+ids["raw"] {
		t.Fatalf("retire output %q", got)
	}
	after := loadKeyring(t, path)
	if after.IsRaw(mustKeyID(t, ids["raw"])) {
		t.Fatal("the RAW key is still in the file")
	}
	allOpen(t, pool, after, d)
	if _, err := after.Open(secretstest.LegacySeal(t, master, []byte("x")), nil); err == nil {
		t.Fatal("a legacy value still opens after the RAW key was retired")
	}

	// Retiring the primary is refused.
	if err := keysRetire(ctx, pool, path, after, ids["primary"], &out); err == nil {
		t.Fatal("retired the primary key")
	}

	if imapHost != "" {
		connectAccount(t, pool, after, d, "the re-sealed password")
	}
}

// connectAccount logs in to the test IMAP server as d's first account, with
// the password keyring opens from the database.
func connectAccount(t *testing.T, pool *pgxpool.Pool, keyring *secrets.Keyring, d legacyData, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	account, err := auth.NewPostgresStore(pool).GetMailAccount(ctx, d.userID, d.accountIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := imapSessionConfig(mailCredentials{keyring: keyring}, directDial, account)
	if err != nil {
		t.Fatalf("%s: imapSessionConfig: %v", what, err)
	}
	session := &imap.Session{}
	if err := session.Connect(ctx, cfg); err != nil {
		t.Fatalf("connect with %s: %v", what, err)
	}
	if err := session.Logout(ctx); err != nil {
		t.Errorf("logout: %v", err)
	}
}

func mustKeyID(t *testing.T, s string) uint32 {
	t.Helper()
	id, err := secrets.ParseKeyID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A second rotation finds everything current.
func TestKeys_Integration_RotateTwice(t *testing.T) {
	pool := keysDatabase(t)
	path, master, _ := initKeyset(t)
	d := storeLegacyData(t, pool, loadKeyring(t, path), master, 2, "", 0, "", "")
	ctx := context.Background()
	keyring := loadKeyring(t, path)
	if _, err := rotate(t, ctx, pool, keyring, rotateBatch, nil); err != nil {
		t.Fatal(err)
	}
	report, err := rotate(t, ctx, pool, keyring, rotateBatch, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range sealedColumns() {
		r, c := counts(t, report, col.Column)
		if r != 0 || c == 0 {
			t.Errorf("%s on the second run: %d re-sealed, %d current", col, r, c)
		}
	}
	if r, c := counts(t, report, auth.IMAPSecretColumn); r != 0 || c != 2 {
		t.Fatalf("imap: %d re-sealed, %d current", r, c)
	}
	allOpen(t, pool, keyring, d)

	// After `keys add`, the next rotation moves everything to the new primary.
	var out bytes.Buffer
	if err := keysAdd(path, &out); err != nil {
		t.Fatal(err)
	}
	next := loadKeyring(t, path)
	report, err = rotate(t, ctx, pool, next, rotateBatch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r, c := counts(t, report, auth.IMAPSecretColumn); r != 2 || c != 0 {
		t.Fatalf("imap after add: %d re-sealed, %d current", r, c)
	}
	if r, c := counts(t, report, importer.PasswordColumn); r != 1 || c != 0 {
		t.Fatalf("import password after add: %d re-sealed, %d current", r, c)
	}
	allOpen(t, pool, next, d)
}

// A rotation stopped between batches leaves the moved values on the new key
// and the rest readable, and the next run finishes the job.
func TestKeys_Integration_InterruptedRotateFinishes(t *testing.T) {
	pool := keysDatabase(t)
	path, master, _ := initKeyset(t)
	d := storeLegacyData(t, pool, loadKeyring(t, path), master, 5, "", 0, "", "")
	keyring := loadKeyring(t, path)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := rotate(t, ctx, pool, keyring, 2, cancel)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted rotate: err = %v, want context.Canceled", err)
	}

	moved, left := 0, 0
	rows, err := pool.Query(context.Background(), `SELECT id::text, imap_secret_encrypted FROM mail_accounts WHERE imap_secret_encrypted IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		id     string
		sealed []byte
	}
	values, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var v row
		err := r.Scan(&v.id, &v.sealed)
		return v, err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range values {
		if _, err := keyring.Open(v.sealed, auth.IMAPSecretColumn.AD(v.id)); err != nil {
			t.Fatalf("account %s unreadable after the interruption: %v", v.id, err)
		}
		if keyring.KeyIDOf(v.sealed) == secrets.RawKeyID {
			left++
		} else {
			moved++
		}
	}
	if moved != 2 || left != 3 {
		t.Fatalf("after one batch: %d moved, %d left; want 2 and 3", moved, left)
	}

	report, err := rotate(t, context.Background(), pool, keyring, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r, c := counts(t, report, auth.IMAPSecretColumn); r != 3 || c != 2 {
		t.Fatalf("second run: %d re-sealed, %d current; report %q", r, c, report)
	}
	allOpen(t, pool, keyring, d)
}

// A value that no key opens is left alone and counted, never a failure.
func TestKeys_Integration_UnreadableValueIsCounted(t *testing.T) {
	pool := keysDatabase(t)
	path, master, _ := initKeyset(t)
	d := storeLegacyData(t, pool, loadKeyring(t, path), master, 1, "", 0, "", "")
	stranger := secretstest.LegacySeal(t, secretstest.MasterKey(t), []byte("lost"))
	if _, err := pool.Exec(context.Background(), `UPDATE mail_accounts SET smtp_secret_encrypted = $1 WHERE id = $2`, stranger, d.accountIDs[0]); err != nil {
		t.Fatal(err)
	}
	report, err := rotate(t, context.Background(), pool, loadKeyring(t, path), rotateBatch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "mail_accounts.smtp_secret_encrypted: 0 re-sealed, 0 already current, 1 unreadable by any key") {
		t.Fatalf("report %q", report)
	}
	var still []byte
	if err := pool.QueryRow(context.Background(), `SELECT smtp_secret_encrypted FROM mail_accounts WHERE id = $1`, d.accountIDs[0]).Scan(&still); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(still, stranger) {
		t.Fatal("the unreadable value was changed")
	}
}
