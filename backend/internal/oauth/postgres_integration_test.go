//go:build integration

package oauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationClients(t *testing.T) *PostgresClients {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run against a migrated PostgreSQL database")
	}
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return NewPostgresClients(pool)
}

func TestPostgresClients_Integration(t *testing.T) {
	store := integrationClients(t)
	ctx := context.Background()
	id, err := newClientID()
	if err != nil {
		t.Fatal(err)
	}
	redirects := []string{"https://assistant.example.org/callback", "http://127.0.0.1/callback"}
	created, err := store.CreateClient(ctx, Client{ID: id, Name: "Example Assistant", RedirectURIs: redirects})
	if err != nil {
		t.Fatal(err)
	}
	if created.CreatedAt.IsZero() || time.Since(created.CreatedAt) > time.Minute {
		t.Errorf("created at %v", created.CreatedAt)
	}
	t.Cleanup(func() {
		if _, err := store.pool.Exec(context.Background(), `DELETE FROM oauth_clients WHERE client_id = $1`, id); err != nil {
			t.Errorf("clean up: %v", err)
		}
	})

	got, err := store.GetClient(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.Name != "Example Assistant" || !slices.Equal(got.RedirectURIs, redirects) || got.Document ||
		!got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("got %+v, want %+v", got, created)
	}

	if _, err := store.GetClient(ctx, fmt.Sprintf("missing-%d", time.Now().UnixNano())); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("missing client: %v", err)
	}
	if _, err := store.CreateClient(ctx, Client{ID: id, Name: "Again", RedirectURIs: redirects}); err == nil {
		t.Error("a second client with the same id was stored")
	}
	if _, err := store.CreateClient(ctx, Client{ID: id + "-empty", Name: "Empty", RedirectURIs: []string{}}); err == nil {
		t.Error("a client without redirect URIs was stored")
	}
}
