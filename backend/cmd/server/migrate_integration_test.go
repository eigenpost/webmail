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
