//go:build integration

package main

// `server migrate` against a real PostgreSQL named by IMAPIO_TEST_DATABASE_URL, each test in an
// empty schema of its own.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/migrations"
	"github.com/jackc/pgx/v5"
)

// emptySchema creates a schema dropped afterwards and returns a connection config whose search
// path starts there, and a connection on it to inspect the result.
func emptySchema(t *testing.T) (*pgx.ConnConfig, *pgx.Conn) {
	t.Helper()
	dbURL := os.Getenv("IMAPIO_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set IMAPIO_TEST_DATABASE_URL to a PostgreSQL to run the migrate tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	schema := "migrate_test_" + hex.EncodeToString(suffix)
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

	cfg, err := pgx.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	// public stays on the path for the extensions the migrations use.
	cfg.RuntimeParams["search_path"] = schema + ",public"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return cfg, conn
}

// upFiles is the embedded up migrations in order, and the version of the last one.
func upFiles(t *testing.T) ([]string, uint) {
	t.Helper()
	files, err := fs.Glob(migrations.Files, "*.up.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("embedded migrations: %v (%d files)", err, len(files))
	}
	slices.Sort(files)
	last, err := strconv.ParseUint(strings.SplitN(files[len(files)-1], "_", 2)[0], 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return files, uint(last)
}

func TestMigrateUpFromEmpty(t *testing.T) {
	cfg, conn := emptySchema(t)
	_, last := upFiles(t)

	from, to, err := migrateUp(cfg, nil)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if from != 0 || to != last {
		t.Fatalf("migrated %d → %d, want 0 → %d", from, to, last)
	}
	// The schema is really there: a table from the first migration and one from the last.
	for _, table := range []string{"users", "scheduled_sends"} {
		var n int
		if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}

	from, to, err = migrateUp(cfg, nil)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if from != last || to != last {
		t.Fatalf("second run migrated %d → %d, want no change at %d", from, to, last)
	}
}

// A database the stand-alone migrate tool brought part of the way carries on from there.
func TestMigrateUpContinuesFromTheMigrateTool(t *testing.T) {
	cfg, conn := emptySchema(t)
	files, last := upFiles(t)
	ctx := context.Background()

	const done = 3
	for _, f := range files[:done] {
		sql, err := migrations.Files.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
	// The table exactly as the migrate tool's postgres driver creates it.
	if _, err := conn.Exec(ctx, "CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1, false)", done); err != nil {
		t.Fatal(err)
	}

	from, to, err := migrateUp(cfg, nil)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if from != done || to != last {
		t.Fatalf("migrated %d → %d, want %d → %d", from, to, done, last)
	}
}

func TestMigrateUpRefusesADirtyDatabase(t *testing.T) {
	cfg, conn := emptySchema(t)
	ctx := context.Background()
	if _, err := conn.Exec(ctx, "CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO schema_migrations VALUES (2, true)"); err != nil {
		t.Fatal(err)
	}

	_, _, err := migrateUp(cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("migrate on a dirty database: %v, want a dirty-database error", err)
	}
	var tables int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 1 {
		t.Fatalf("%d tables in the schema, want only schema_migrations: a dirty database must be left alone", tables)
	}
}

// Provider accounts arrive on a database holding password accounts: those stay as they were, a
// provider row goes in whole, a row mixing the two is refused, and going back is refused while a
// provider row exists.
func TestMigrateProviderAccounts(t *testing.T) {
	cfg, conn := emptySchema(t)
	files, last := upFiles(t)
	ctx := context.Background()

	const before = 13
	for _, f := range files {
		if !strings.HasPrefix(f, "00") || f >= "0014" {
			continue
		}
		sql, err := migrations.Files.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
	if _, err := conn.Exec(ctx, "CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1, false)", before); err != nil {
		t.Fatal(err)
	}

	var userID, passwordAccount string
	if err := conn.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx,
		`INSERT INTO mail_accounts (owner_user_id, is_primary, imap_host, imap_port, imap_tls_mode, imap_username, imap_secret_encrypted,
			sieve_host, sieve_port, sieve_tls_mode)
		 VALUES ($1, true, 'imap.example.com', 993, 'tls', 'alice@example.com', '\x01'::bytea, 'imap.example.com', 4190, 'starttls')
		 RETURNING id::text`, userID).Scan(&passwordAccount); err != nil {
		t.Fatal(err)
	}

	from, to, err := migrateUp(cfg, nil)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if from != before || to != last {
		t.Fatalf("migrated %d → %d, want %d → %d", from, to, before, last)
	}

	var kind string
	var secret, grant []byte
	if err := conn.QueryRow(ctx,
		`SELECT sign_in_kind, imap_secret_encrypted, provider_grant_encrypted FROM mail_accounts WHERE id = $1`, passwordAccount,
	).Scan(&kind, &secret, &grant); err != nil {
		t.Fatal(err)
	}
	if kind != "password" || string(secret) != "\x01" || grant != nil {
		t.Fatalf("existing account after the migration: kind %q, secret %x, grant %x; want a password account as it was", kind, secret, grant)
	}

	insert := func(kind string, imapSecret, grant []byte, sieveHost *string) error {
		_, err := conn.Exec(ctx,
			`INSERT INTO mail_accounts (owner_user_id, imap_host, imap_port, imap_tls_mode, imap_username, imap_secret_encrypted,
				smtp_host, smtp_port, smtp_tls_mode, smtp_username, sieve_host, sieve_port, sieve_tls_mode,
				sign_in_kind, provider_grant_encrypted)
			 VALUES ($1, 'imap.gmail.com', 993, 'tls', $2, $3, 'smtp.gmail.com', 465, 'tls', $2,
				$5, CASE WHEN $5::text IS NULL THEN NULL ELSE 4190 END, CASE WHEN $5::text IS NULL THEN NULL ELSE 'starttls' END,
				$4, $6)`,
			userID, "bob-"+kind+"@example.org", imapSecret, kind, sieveHost, grant)
		return err
	}
	if err := insert("google", nil, []byte{2}, nil); err != nil {
		t.Fatalf("a whole provider account was refused: %v", err)
	}
	sieve := "sieve.example.org"
	for name, err := range map[string]error{
		"provider account with a password": insert("microsoft", []byte{1}, []byte{2}, nil),
		"provider account without a grant": insert("microsoft", nil, nil, nil),
		"provider account with sieve":      insert("microsoft", nil, []byte{2}, &sieve),
		"password account with a grant":    insert("password", []byte{1}, []byte{2}, nil),
		"password account without one":     insert("password", nil, nil, nil),
		"unknown kind":                     insert("yahoo", nil, []byte{2}, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") {
			t.Errorf("%s: %v, want a check violation", name, err)
		}
	}

	down, err := migrations.Files.ReadFile("0014_provider_accounts.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(down)); err == nil || !strings.Contains(err.Error(), "remove them") {
		t.Fatalf("down with a provider account: %v, want it refused", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM mail_accounts WHERE sign_in_kind <> 'password'`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down without provider accounts: %v", err)
	}
	if err := conn.QueryRow(ctx, `SELECT imap_secret_encrypted FROM mail_accounts WHERE id = $1`, passwordAccount).Scan(&secret); err != nil || string(secret) != "\x01" {
		t.Fatalf("password account after down: %x, %v", secret, err)
	}
}

// Dashboard brands and provider settings: whole rows go in, half ones are refused, and down takes
// both tables away.
func TestMigrateDomainBrands(t *testing.T) {
	cfg, conn := emptySchema(t)
	ctx := context.Background()
	if _, _, err := migrateUp(cfg, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ok := map[string]string{
		"brand without a logo":      `INSERT INTO domain_brands (domain, name, accent) VALUES ('example.org', 'Example', '#0a66c2')`,
		"brand with a logo":         `INSERT INTO domain_brands (domain, name, logo, logo_type) VALUES ('example.net', 'Example', '\x89'::bytea, 'image/png')`,
		"google without a tenant":   `INSERT INTO provider_settings (provider, client_id, secret_sealed) VALUES ('google', 'id', '\x01'::bytea)`,
		"microsoft with its tenant": `INSERT INTO provider_settings (provider, client_id, secret_sealed, tenant) VALUES ('microsoft', 'id', '\x01'::bytea, 'common')`,
	}
	for name, sql := range ok {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Each refusal below must be its own rule's, not the primary key's.
	if _, err := conn.Exec(ctx, `DELETE FROM provider_settings`); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"upper-case domain":      `INSERT INTO domain_brands (domain, name) VALUES ('Example.com', 'Example')`,
		"empty name":             `INSERT INTO domain_brands (domain, name) VALUES ('example.com', '')`,
		"bad accent":             `INSERT INTO domain_brands (domain, name, accent) VALUES ('example.com', 'Example', 'blue')`,
		"logo without its type":  `INSERT INTO domain_brands (domain, name, logo) VALUES ('example.com', 'Example', '\x89'::bytea)`,
		"logo of another type":   `INSERT INTO domain_brands (domain, name, logo, logo_type) VALUES ('example.com', 'Example', '\x89'::bytea, 'image/gif')`,
		"logo over 256 KB":       `INSERT INTO domain_brands (domain, name, logo, logo_type) VALUES ('example.com', 'Example', decode(repeat('00', 262145), 'hex'), 'image/png')`,
		"unknown provider":       `INSERT INTO provider_settings (provider, client_id, secret_sealed) VALUES ('yahoo', 'id', '\x01'::bytea)`,
		"google with a tenant":   `INSERT INTO provider_settings (provider, client_id, secret_sealed, tenant) VALUES ('google', 'id', '\x01'::bytea, 'common')`,
		"microsoft without one":  `INSERT INTO provider_settings (provider, client_id, secret_sealed) VALUES ('microsoft', 'id', '\x01'::bytea)`,
		"provider without an id": `INSERT INTO provider_settings (provider, client_id, secret_sealed) VALUES ('google', '', '\x01'::bytea)`,
	} {
		if _, err := conn.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") {
			t.Errorf("%s: %v, want a check violation", name, err)
		}
	}
	down, err := migrations.Files.ReadFile("0015_domain_brands.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('domain_brands', 'provider_settings') AND table_schema = current_schema()`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tables left after down: %d, %v", n, err)
	}
}
