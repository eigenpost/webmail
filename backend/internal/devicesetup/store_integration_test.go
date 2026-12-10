//go:build integration

package devicesetup

// Runs against a migrated PostgreSQL named by EIGENPOST_TEST_DATABASE_URL, as
// the other store tests do; skips without it. Every test makes its own user
// and account and looks only at their rows, so rows left by earlier runs
// don't matter.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationStore(t *testing.T) (*Store, *auth.PostgresStore) {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a migrated PostgreSQL to run the store tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("pool.Ping: %v", err)
	}
	t.Cleanup(pool.Close)
	return NewStore(pool), auth.NewPostgresStore(pool)
}

func newAccount(t *testing.T, store *auth.PostgresStore) (userID, accountID string) {
	t.Helper()
	u, a, err := store.CreateUserWithPrimaryAccount(context.Background(), auth.MailAccount{
		IMAPHost:            "imap.example.com",
		IMAPPort:            993,
		IMAPTLSMode:         imap.TLSModeTLS,
		IMAPUsername:        fmt.Sprintf("alice-device-%d@example.com", time.Now().UnixNano()),
		IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount: %v", err)
	}
	return u.ID, a.ID
}

func newHash(t *testing.T) []byte {
	t.Helper()
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(token)
	return sum[:]
}

func TestStoreLinks(t *testing.T) {
	store, users := integrationStore(t)
	ctx := context.Background()
	userID, accountID := newAccount(t, users)
	// Far in the past, so Due finds these rows and no other test's.
	// Whole seconds, as links are made: PostgreSQL keeps no nanoseconds.
	created := time.Date(2001, 1, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(time.Now().UnixNano() % int64(time.Hour))).Truncate(time.Second)
	hash := newHash(t)
	link := Link{UserID: userID, AccountID: accountID, AppPasswordID: 7, ProfileSealed: []byte("sealed"), Domain: "example.com", CreatedAt: created}
	if err := store.Create(ctx, hash, link); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := store.Get(ctx, hash)
	if err != nil || got.UserID != userID || got.AccountID != accountID || got.AppPasswordID != 7 ||
		!bytes.Equal(got.ProfileSealed, link.ProfileSealed) || got.Domain != "example.com" || !got.CreatedAt.Equal(created) || !got.FirstDownloadAt.IsZero() {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := store.Get(ctx, newHash(t)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown hash: err = %v, want ErrNotFound", err)
	}

	// The first download stays the first.
	first := created.Add(time.Minute)
	for _, at := range []time.Time{first, first.Add(time.Minute)} {
		if err := store.MarkDownloaded(ctx, hash, at); err != nil {
			t.Fatalf("MarkDownloaded: %v", err)
		}
	}
	if got, err := store.Get(ctx, hash); err != nil || !got.FirstDownloadAt.Equal(first) {
		t.Errorf("first download = %v, %v; want %v", got.FirstDownloadAt, err, first)
	}

	later := newHash(t)
	if err := store.Create(ctx, later, Link{UserID: userID, AccountID: accountID, AppPasswordID: 8, ProfileSealed: []byte("x"), Domain: "example.com", CreatedAt: created.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ofAccount := func(due []Due) []int64 {
		var out []int64
		for _, d := range due {
			if d.AccountID == accountID {
				out = append(out, d.AppPasswordID)
			}
		}
		return out
	}
	due, err := store.Due(ctx, created)
	if got := ofAccount(due); err != nil || len(got) != 1 || got[0] != 7 {
		t.Fatalf("Due = %v, %v; want [7]", got, err)
	}

	if err := store.Delete(ctx, hash); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, hash); err != nil {
		t.Errorf("Delete again: %v", err)
	}
	if _, err := store.Get(ctx, hash); !errors.Is(err, ErrNotFound) {
		t.Errorf("after Delete: err = %v, want ErrNotFound", err)
	}

	if err := store.Delete(ctx, later); err != nil {
		t.Errorf("Delete: %v", err)
	}
}
