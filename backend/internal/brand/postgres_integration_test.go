//go:build integration

package brand

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The dashboard's brands kept in Postgres, through the store as the server uses it.
func TestPostgresRows_Integration(t *testing.T) {
	url := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EIGENPOST_TEST_DATABASE_URL not set")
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
	const host = "mail.brand-integration.example.net"
	name := "Net Co " + adminID[:8]
	ids := []string{}
	t.Cleanup(func() {
		for _, id := range ids {
			if _, err := pool.Exec(context.Background(), `DELETE FROM brands WHERE id::text = $1`, id); err != nil {
				t.Error(err)
			}
		}
	})

	s := NewStore(testConfig(t))
	if err := s.Open(ctx, &PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	id, err := s.Create(ctx, Row{Name: name, Accent: "#0a66c2", Logo: testPNG, LogoType: LogoPNG, UpdatedBy: adminID})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ids = append(ids, id)
	stored, ok := s.Stored(id)
	if !ok || stored.UpdatedBy != adminID || stored.UpdatedAt.IsZero() || string(stored.Logo) != string(testPNG) {
		t.Fatalf("stored = %+v", stored)
	}
	if _, err := s.Create(ctx, Row{Name: strings.ToUpper(name)}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("a second brand of the same name: %v", err)
	}
	if err := s.Assign(ctx, id, []string{host}, []string{domain}, nil); err != nil {
		t.Fatalf("assign: %v", err)
	}
	// Saved again without a logo: the row has none, and reads back that way.
	if err := s.Update(ctx, Row{ID: id, Name: name + " 2"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	// A second brand given the same host takes it.
	other, err := s.Create(ctx, Row{Name: name + " other"})
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, other)
	if err := s.Assign(ctx, other, []string{host}, nil, nil); err != nil {
		t.Fatalf("assign the host again: %v", err)
	}
	again := NewStore(testConfig(t))
	if err := again.Open(ctx, &PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if b := again.BrandFor(domain); b == nil || b.Name != name+" 2" || b.LogoURL != "" || b.BrandAccent() != "" {
		t.Errorf("read back = %+v", b)
	}
	if b := again.BrandForHost(host); b == nil || b.Name != name+" other" {
		t.Errorf("host after the move = %+v", b)
	}
	// The variants and colours go in and come back whole.
	variants, err := s.Create(ctx, Row{
		Name: name + " variants", Accent: "#0a66c2", AccentDark: "#ffd500", LogoHeight: 28,
		LogoDark: testPNG, LogoDarkType: LogoPNG, Icon: testPNG, Favicon: testPNG, FaviconType: LogoPNG,
		Surfaces: &config.BrandSurfaces{Background: "#030303"}, SurfacesLight: &config.BrandSurfaces{Background: "#fbfaf7"},
	})
	if err != nil {
		t.Fatalf("create with variants: %v", err)
	}
	ids = append(ids, variants)
	read := NewStore(testConfig(t))
	if err := read.Open(ctx, &PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if got, ok := read.Stored(variants); !ok || got.AccentDark != "#ffd500" || got.LogoHeight != 28 || string(got.Icon) != string(testPNG) ||
		got.FaviconType != LogoPNG || got.LogoDarkType != LogoPNG || got.Surfaces == nil || got.Surfaces.Background != "#030303" ||
		got.SurfacesLight == nil || got.SurfacesLight.Background != "#fbfaf7" {
		t.Errorf("variants read back = %+v", got)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); !errors.Is(err, ErrNoBrand) {
		t.Errorf("delete twice: %v", err)
	}
	if err := s.Assign(ctx, id, nil, nil, nil); !errors.Is(err, ErrNoBrand) {
		t.Errorf("assign to a deleted brand: %v", err)
	}
}
