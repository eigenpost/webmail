//go:build integration

package provider

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A registration kept in Postgres with its secret sealed, read back by a new
// store as after a restart.
func TestPostgresSettings_Integration(t *testing.T) {
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("EIGENPOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// The table holds one row per provider for the whole database, so this
	// test leaves it as it found it.
	if _, err := pool.Exec(ctx, `DELETE FROM provider_settings`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM provider_settings`); err != nil {
			t.Error(err)
		}
	})
	var adminID string
	if err := pool.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	regs := &testRegistrations{}
	srv := httptest.NewServer(http.HandlerFunc(regs.serve))
	t.Cleanup(srv.Close)
	file, err := config.Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := secretstest.Keyring(t)
	open := func() (*Store, *Set) {
		set := NewSet(nil)
		s := NewStore(file, keys, set, WithTestEndpoint(func(name, tenant string) string {
			// The fake answers only in the directory the app lives in, as Microsoft does.
			return srv.URL + "/" + name + "/token?tenant=" + url.QueryEscape(tenant)
		}))
		if err := s.Open(ctx, &PostgresSettings{Pool: pool}); err != nil {
			t.Fatal(err)
		}
		return s, set
	}
	s, _ := open()
	if err := s.Put(ctx, Microsoft, rightID, rightSecret, "organizations", appDirectory, adminID); err != nil {
		t.Fatalf("put: %v", err)
	}
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT secret_sealed FROM provider_settings WHERE provider = 'microsoft'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(rightSecret)) {
		t.Fatal("the secret is stored in the clear")
	}
	restarted, set := open()
	if p := set.Get(Microsoft); p == nil || p.oauth.ClientSecret != rightSecret {
		t.Fatal("the stored registration isn't in service after a restart")
	}
	if v := restarted.View(Microsoft); v.Origin != OriginDashboard || v.Tenant != "organizations" || v.SecretSetAt.IsZero() {
		t.Errorf("view = %+v", v)
	}
	if err := restarted.Delete(ctx, Microsoft); err != nil {
		t.Fatal(err)
	}
}
