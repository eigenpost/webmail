//go:build integration

package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// freshSchemaPool returns a pool on a schema of this test's own, with every
// migration applied: these tests count administrators, which the tests
// sharing the main schema add at any time.
func freshSchemaPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run integration tests against a real PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	schema := "admin_test_" + hex.EncodeToString(suffix)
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
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, err := fs.Glob(migrations.Files, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	for _, name := range files {
		sql, err := fs.ReadFile(migrations.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return pool
}

func insertUser(t *testing.T, pool *pgxpool.Pool, address string, admin bool) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (is_administrator, sign_in_address) VALUES ($1, $2) RETURNING id`, admin, address).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Two administrators taking each other's role at once leave exactly one.
func TestPostgresStore_Integration_LastAdministrator(t *testing.T) {
	pool := freshSchemaPool(t)
	store := NewPostgresStore(pool)
	ctx := context.Background()
	alice := insertUser(t, pool, "alice@example.org", true)
	bob := insertUser(t, pool, "bob@example.org", true)

	for round := range 25 {
		if _, err := pool.Exec(ctx, `UPDATE users SET is_administrator = true`); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []string{alice, bob} {
			wg.Go(func() { errs[i] = store.SetAdministrator(ctx, id, false) })
		}
		wg.Wait()
		refused := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, ErrLastAdministrator):
				refused++
			case err != nil:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		n, err := store.CountAdministrators(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 || refused != 1 {
			t.Fatalf("round %d: %d administrators left, %d refused", round, n, refused)
		}
	}

	if err := store.SetAdministrator(ctx, "00000000-0000-0000-0000-000000000000", true); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	if err := store.SetAdministrator(ctx, "not-an-id", true); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("malformed id: %v", err)
	}
	users, err := store.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("users = %+v, %v", users, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO two_factor_credentials (user_id, totp_secret_encrypted) VALUES ($1, '\x01')`, bob); err != nil {
		t.Fatal(err)
	}
	users, err = store.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.TwoFactor != (u.ID == bob) || (u.ID == alice && u.Address != "alice@example.org") {
			t.Errorf("user = %+v", u)
		}
	}
}

func TestAdminActivityLog_Integration(t *testing.T) {
	pool := freshSchemaPool(t)
	log := NewAdminActivityLog(pool)
	ctx := context.Background()
	alice := insertUser(t, pool, "alice@example.org", true)
	bob := insertUser(t, pool, "bob@example.org", true)

	for i := range 5 {
		who := alice
		if i%2 == 1 {
			who = bob
		}
		if err := log.RecordAdminActivity(ctx, who, "mailbox.add", "m"+string(rune('0'+i))+"@example.org"); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.RecordAdminActivity(ctx, alice, "", "x"); !errors.Is(err, ErrBadActivity) {
		t.Errorf("no action: %v", err)
	}
	if err := log.RecordAdminActivity(ctx, alice, "Not An Action", "x"); err == nil {
		t.Error("the table took a malformed action")
	}

	all, err := log.ListAdminActivity(ctx, ActivityFilter{}, 0, 3)
	if err != nil || len(all) != 3 || all[0].Target != "m4@example.org" || all[0].UserAddress != "alice@example.org" || all[1].UserID != bob {
		t.Fatalf("newest = %+v, %v", all, err)
	}
	rest, err := log.ListAdminActivity(ctx, ActivityFilter{}, all[2].ID, 3)
	if err != nil || len(rest) != 2 || rest[1].Target != "m0@example.org" {
		t.Errorf("next page = %+v, %v", rest, err)
	}
	bobs, err := log.ListAdminActivity(ctx, ActivityFilter{UserID: bob}, 0, 10)
	if err != nil || len(bobs) != 2 {
		t.Errorf("bob's = %+v, %v", bobs, err)
	}
	if none, err := log.ListAdminActivity(ctx, ActivityFilter{UserID: "not-an-id"}, 0, 10); err != nil || len(none) != 0 {
		t.Errorf("malformed user = %+v, %v", none, err)
	}

	// The domain filter takes the domain itself and addresses at it, not
	// another domain ending the same, and pages by what it matches.
	for _, target := range []string{"example.net", "Carol@Example.net", "dave@sub.example.net", "erin@notexample.net", "42"} {
		if err := log.RecordAdminActivity(ctx, alice, "domain.add", target); err != nil {
			t.Fatal(err)
		}
	}
	net, err := log.ListAdminActivity(ctx, ActivityFilter{Domain: "example.net"}, 0, 1)
	if err != nil || len(net) != 1 || net[0].Target != "Carol@Example.net" {
		t.Fatalf("example.net, first page = %+v, %v", net, err)
	}
	net, err = log.ListAdminActivity(ctx, ActivityFilter{Domain: "example.net"}, net[0].ID, 10)
	if err != nil || len(net) != 1 || net[0].Target != "example.net" {
		t.Errorf("example.net, next page = %+v, %v", net, err)
	}
	if bobs, err := log.ListAdminActivity(ctx, ActivityFilter{UserID: bob, Domain: "example.net"}, 0, 10); err != nil || len(bobs) != 0 {
		t.Errorf("bob at example.net = %+v, %v", bobs, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE admin_activity SET at = now() - interval '91 days' WHERE target = 'm0@example.org'`); err != nil {
		t.Fatal(err)
	}
	n, err := log.PruneActivity(ctx, AdminActivityKeep)
	if err != nil || n != 1 {
		t.Errorf("pruned %d, %v", n, err)
	}

}

// An action may name a sub-step after a second dot, as the system mail test
// does; the table still refuses one that names nothing after a dot.
func TestAdminActivityLog_Integration_SubStepActions(t *testing.T) {
	pool := freshSchemaPool(t)
	log := NewAdminActivityLog(pool)
	ctx := context.Background()
	alice := insertUser(t, pool, "alice@example.org", true)

	for _, action := range []string{"settings.systemMail.test", "dkim.rotate", "queue.holdRule.add"} {
		if err := log.RecordAdminActivity(ctx, alice, action, "example.org"); err != nil {
			t.Errorf("%s: %v", action, err)
		}
	}
	for _, action := range []string{"settings", "settings..test", "settings.systemMail.", "Settings.systemMail"} {
		if err := log.RecordAdminActivity(ctx, alice, action, "example.org"); err == nil {
			t.Errorf("the table took %q", action)
		}
	}
	all, err := log.ListAdminActivity(ctx, ActivityFilter{}, 0, 10)
	if err != nil || len(all) != 3 || all[2].Action != "settings.systemMail.test" {
		t.Errorf("entries = %+v, %v", all, err)
	}
}
