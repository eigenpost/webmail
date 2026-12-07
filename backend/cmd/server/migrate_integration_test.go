//go:build integration

package main

// `server migrate` against a real PostgreSQL named by EIGENPOST_TEST_DATABASE_URL, each test in an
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

	"github.com/eigenpost/webmail/backend/migrations"
	"github.com/jackc/pgx/v5"
)

// emptySchema creates a schema dropped afterwards and returns a connection config whose search
// path starts there, and a connection on it to inspect the result.
func emptySchema(t *testing.T) (*pgx.ConnConfig, *pgx.Conn) {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a PostgreSQL to run the migrate tests")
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

// upTo applies the embedded up migrations before version stop by hand and
// records the last as done, as the migrate tool would have.
func upTo(t *testing.T, conn *pgx.Conn, stop string) {
	t.Helper()
	ctx := context.Background()
	files, _ := upFiles(t)
	last := 0
	for _, f := range files {
		if f >= stop {
			continue
		}
		sql, err := migrations.Files.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
		n, err := strconv.Atoi(strings.SplitN(f, "_", 2)[0])
		if err != nil {
			t.Fatal(err)
		}
		last = n
	}
	if _, err := conn.Exec(ctx, "CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1, false)", last); err != nil {
		t.Fatal(err)
	}
}

// Dashboard brands per domain and provider settings: whole rows go in, half
// ones are refused, and down takes both tables away.
func TestMigrateDomainBrands(t *testing.T) {
	_, conn := emptySchema(t)
	ctx := context.Background()
	upTo(t, conn, "0019")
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

// Brands set per domain before become one brand each, given to that domain,
// with their name, look and logo. A name another brand already has (in any
// case) gets its domain added; a blank one becomes the domain. Down gives each
// domain its brand back.
func TestMigrateNamedBrands(t *testing.T) {
	cfg, conn := emptySchema(t)
	ctx := context.Background()
	upTo(t, conn, "0019")
	var adminID string
	if err := conn.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO domain_brands (domain, name, accent, radius, updated_by) VALUES ('example.org', 'Example', '#0a66c2', '0.5rem', '` + adminID + `')`,
		// The same name in another case on a later domain: names are unique now.
		`INSERT INTO domain_brands (domain, name, logo, logo_type) VALUES ('example.xyz', 'EXAMPLE', '\x89'::bytea, 'image/png')`,
		// A name of only spaces, which the old table let through.
		`INSERT INTO domain_brands (domain, name) VALUES ('example.com', '   ')`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := migrateUp(cfg, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	type moved struct {
		name, accent, radius, logoType, by string
		logo                               []byte
	}
	got := map[string]moved{}
	rows, err := conn.Query(ctx, `SELECT a.name, b.name, coalesce(b.accent, ''), coalesce(b.radius, ''), b.logo, coalesce(b.logo_type, ''), coalesce(b.updated_by::text, '')
		FROM brand_assignments a JOIN brands b ON b.id = a.brand_id WHERE a.kind = 'domain'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var domain string
		var m moved
		if err := rows.Scan(&domain, &m.name, &m.accent, &m.radius, &m.logo, &m.logoType, &m.by); err != nil {
			t.Fatal(err)
		}
		got[domain] = m
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if org := got["example.org"]; len(got) != 3 || org.name != "Example" || org.accent != "#0a66c2" || org.radius != "0.5rem" || org.by != adminID || org.logo != nil {
		t.Errorf("example.org's brand after the migration = %+v (of %d)", org, len(got))
	}
	if xyz := got["example.xyz"]; xyz.name != "EXAMPLE (example.xyz)" || xyz.logoType != "image/png" || string(xyz.logo) != "\x89" {
		t.Errorf("example.xyz's brand after the migration = %+v", xyz)
	}
	if com := got["example.com"]; com.name != "example.com" {
		t.Errorf("example.com's blank-named brand after the migration = %+v", com)
	}
	var brands int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM brands`).Scan(&brands); err != nil || brands != 3 {
		t.Errorf("%d brands, %v; want one per domain", brands, err)
	}

	for name, sql := range map[string]string{
		"a name taken in another case": `INSERT INTO brands (name) VALUES ('example')`,
		"a domain given twice":         `INSERT INTO brand_assignments (kind, name, brand_id) SELECT 'domain', 'example.org', id FROM brands WHERE name = 'example.com'`,
	} {
		if _, err := conn.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23505") {
			t.Errorf("%s: %v, want a unique violation", name, err)
		}
	}
	for name, sql := range map[string]string{
		"a name over 64 characters": `INSERT INTO brands (name) VALUES (repeat('x', 65))`,
		"an upper-case host":        `INSERT INTO brand_assignments (kind, name, brand_id) SELECT 'host', 'Mail.example.org', id FROM brands LIMIT 1`,
		"an unknown kind":           `INSERT INTO brand_assignments (kind, name, brand_id) SELECT 'group', 'staff', id FROM brands LIMIT 1`,
	} {
		if _, err := conn.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") {
			t.Errorf("%s: %v, want a check violation", name, err)
		}
	}

	for _, f := range []string{"0021_brand_variants.down.sql", "0020_domain_checks.down.sql", "0019_named_brands.down.sql"} {
		down, err := migrations.Files.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(down)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	var name, accent string
	if err := conn.QueryRow(ctx, `SELECT name, coalesce(accent, '') FROM domain_brands WHERE domain = 'example.org'`).Scan(&name, &accent); err != nil ||
		name != "Example" || accent != "#0a66c2" {
		t.Errorf("example.org after down = %q %q, %v", name, accent, err)
	}
}

// Each domain's last check is kept whole, one row a domain.
func TestMigrateDomainChecks(t *testing.T) {
	cfg, conn := emptySchema(t)
	ctx := context.Background()
	if _, _, err := migrateUp(cfg, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO domain_checks (domain, checks, checked_at) VALUES ('example.org', '[]', now())`); err != nil {
		t.Fatalf("a check: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO domain_checks (domain, checks, checked_at) VALUES ('Example.com', '[]', now())`); err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") {
		t.Errorf("an upper-case domain: %v, want a check violation", err)
	}
}
