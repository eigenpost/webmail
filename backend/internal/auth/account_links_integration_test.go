//go:build integration

package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	t.Run("set-password links: one open per mailbox, used once", func(t *testing.T) {
		mailbox := fmt.Sprintf("bob-%d@example.org", time.Now().UnixNano())
		send := func(t *testing.T, expires time.Time) string {
			t.Helper()
			token, err := newLinkToken()
			if err != nil {
				t.Fatal(err)
			}
			link, err := store.CreateAccountLink(ctx, token, AccountLink{
				Kind: LinkSetPassword, Address: mailbox, RecoveryAddress: "bob@example.net", CreatedBy: user.ID, ExpiresAt: expires,
			})
			if err != nil {
				t.Fatal(err)
			}
			if link.UserID != "" || link.Address != mailbox || link.RecoveryAddress != "bob@example.net" || link.CreatedBy != user.ID {
				t.Fatalf("stored %+v", link)
			}
			return token
		}
		expired := send(t, now.Add(-time.Second))
		if _, err := store.FindAccountLink(ctx, expired, LinkSetPassword, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("expired: %v", err)
		}
		older := send(t, now.Add(72*time.Hour))
		newer := send(t, now.Add(72*time.Hour))
		if _, err := store.FindAccountLink(ctx, older, LinkSetPassword, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("older after a resend: %v", err)
		}
		if _, err := store.FindAccountLink(ctx, newer, LinkSetPassword, now); err != nil {
			t.Fatalf("newer: %v", err)
		}
		if _, err := store.UseAccountLink(ctx, newer, LinkSetPassword, now); err != nil {
			t.Fatalf("use: %v", err)
		}
		if _, err := store.UseAccountLink(ctx, newer, LinkSetPassword, now); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("second use: %v", err)
		}
		// Another mailbox's link is left alone.
		other, err := newLinkToken()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateAccountLink(ctx, other, AccountLink{Kind: LinkSetPassword, Address: "carol-" + mailbox, CreatedBy: user.ID, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		send(t, now.Add(72*time.Hour))
		if _, err := store.FindAccountLink(ctx, other, LinkSetPassword, now); err != nil {
			t.Fatalf("another mailbox's link: %v", err)
		}
	})
	t.Run("users holding a mailbox", func(t *testing.T) {
		holders, err := store.UsersHoldingMailbox(ctx, "IMAP.Example.com.", strings.ToUpper(userName(t, store, user.ID)))
		if err != nil || len(holders) != 1 || holders[0] != user.ID {
			t.Fatalf("holders = %v, %v", holders, err)
		}
		if holders, err := store.UsersHoldingMailbox(ctx, "imap.example.net", userName(t, store, user.ID)); err != nil || len(holders) != 0 {
			t.Fatalf("another host: %v, %v", holders, err)
		}
	})
}

// userName is the IMAP username of userID's primary account.
func userName(t *testing.T, store *PostgresStore, userID string) string {
	t.Helper()
	accounts, err := store.ListMailAccounts(context.Background(), userID)
	if err != nil || len(accounts) == 0 {
		t.Fatalf("accounts: %v, %v", accounts, err)
	}
	return accounts[0].IMAPUsername
}
