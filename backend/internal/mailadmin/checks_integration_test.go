//go:build integration

package mailadmin

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// One domain's kept check reads back as saved, and a domain never checked
// isn't mistaken for one that passed.
func TestDomainCheck_Integration(t *testing.T) {
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a migrated PostgreSQL to run the store tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := &PostgresChecks{Pool: pool}
	const domain = "domain-check.example.com"
	remove := func() {
		if err := store.DeleteDomainChecks(context.Background(), domain); err != nil {
			t.Error(err)
		}
	}
	remove()
	t.Cleanup(remove)
	if _, ok, err := store.DomainCheck(ctx, domain); ok || err != nil {
		t.Fatalf("never checked: %v, %v", ok, err)
	}
	want := []MoxCheck{{Area: "SPF", Errors: []string{"no SPF record"}}}
	if err := store.SaveDomainChecks(ctx, domain, want, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.DomainCheck(ctx, domain)
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("DomainCheck() = %+v, %v, %v; want %+v", got, ok, err, want)
	}
}
