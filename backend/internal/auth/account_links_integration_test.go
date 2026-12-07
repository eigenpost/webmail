//go:build integration

package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// The link rules live in SQL, so they are proven against the real database.
func TestAccountLinks_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	user, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
		IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: fmt.Sprintf("alice-links-%d", time.Now().UnixNano()), IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	create := func(t *testing.T, expires time.Time) string {
		t.Helper()
		token, err := newLinkToken()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateAccountLink(ctx, token, AccountLink{Kind: LinkReset, UserID: user.ID, ExpiresAt: expires}); err != nil {
			t.Fatal(err)
		}
		return token
	}

	t.Run("works once", func(t *testing.T) {
		token := create(t, now.Add(time.Hour))
		if _, err := store.FindAccountLink(ctx, token, LinkReset, now); err != nil {
			t.Fatalf("find: %v", err)
		}
		if _, err := store.FindAccountLink(ctx, token, LinkConfirmRecovery, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("another kind: %v", err)
		}
		if _, err := store.UseAccountLink(ctx, token, LinkReset, now); err != nil {
			t.Fatalf("use: %v", err)
		}
		if _, err := store.UseAccountLink(ctx, token, LinkReset, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("second use: %v", err)
		}
	})
	t.Run("expired", func(t *testing.T) {
		token := create(t, now.Add(-time.Second))
		if _, err := store.FindAccountLink(ctx, token, LinkReset, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("replaced by a newer one", func(t *testing.T) {
		older := create(t, now.Add(time.Hour))
		newer := create(t, now.Add(time.Hour))
		if _, err := store.FindAccountLink(ctx, older, LinkReset, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("older: %v", err)
		}
		if _, err := store.FindAccountLink(ctx, newer, LinkReset, now); err != nil {
			t.Fatalf("newer: %v", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if _, err := store.FindAccountLink(ctx, "not-a-token", LinkReset, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("two uses at once let one through", func(t *testing.T) {
		token := create(t, now.Add(time.Hour))
		var wins atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, err := store.UseAccountLink(ctx, token, LinkReset, now); err == nil {
					wins.Add(1)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("%d uses succeeded", wins.Load())
		}
	})
	t.Run("pending recovery address", func(t *testing.T) {
		token, err := newLinkToken()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateAccountLink(ctx, token, AccountLink{Kind: LinkConfirmRecovery, UserID: user.ID, Address: "bob@example.net", ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if address, ok, err := store.PendingRecoveryAddress(ctx, user.ID, now); err != nil || !ok || address != "bob@example.net" {
			t.Fatalf("pending: %q %v %v", address, ok, err)
		}
		if _, err := store.UseAccountLink(ctx, token, LinkConfirmRecovery, now); err != nil {
			t.Fatal(err)
		}
		if err := store.SetRecoveryAddress(ctx, user.ID, "bob@example.net"); err != nil {
			t.Fatal(err)
		}
		if address, ok, err := store.GetRecoveryAddress(ctx, user.ID); err != nil || !ok || address != "bob@example.net" {
			t.Fatalf("confirmed: %q %v %v", address, ok, err)
		}
		if _, ok, _ := store.PendingRecoveryAddress(ctx, user.ID, now); ok {
			t.Fatal("still pending after use")
		}
	})
}
