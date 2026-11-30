//go:build integration

package brand

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The dashboard's brands kept in Postgres, through the store as the server uses it.
func TestPostgresRows_Integration(t *testing.T) {
	url := os.Getenv("IMAPIO_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IMAPIO_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var adminID string
	if err := pool.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	const domain = "brand-integration.example.net"
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM domain_brands WHERE domain = $1`, domain); err != nil {
			t.Error(err)
		}
	})

	s := NewStore(testConfig(t))
	if err := s.Open(ctx, &PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Row{Domain: domain, Name: "Net Co", Accent: "#0a66c2", Logo: testPNG, LogoType: LogoPNG, UpdatedBy: adminID}); err != nil {
		t.Fatalf("put: %v", err)
	}
	stored, ok := s.Stored(domain)
	if !ok || stored.UpdatedBy != adminID || stored.UpdatedAt.IsZero() || string(stored.Logo) != string(testPNG) {
		t.Fatalf("stored = %+v", stored)
	}
	// Saved again without a logo: the row has none, and reads back that way.
	if err := s.Put(ctx, Row{Domain: domain, Name: "Net Co 2"}); err != nil {
		t.Fatalf("put again: %v", err)
	}
	again := NewStore(testConfig(t))
	if err := again.Open(ctx, &PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if b, origin := again.Served(domain); origin != SourceDashboard || b.Name != "Net Co 2" || b.LogoURL != "" || b.BrandAccent() != "" {
		t.Errorf("read back = %+v %s", b, origin)
	}
	if err := s.Delete(ctx, domain); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, domain); err != ErrNoBrand {
		t.Errorf("delete twice: %v", err)
	}
}
