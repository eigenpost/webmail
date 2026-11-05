package auth

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// checkSignInRace signs addr in twice at once: both pass the "no such user"
// lookup before either creates one, because the IMAP check holds each until
// the other has arrived. Both must get in, as one User with one account
// (specs/023 T016). It runs against the in-memory fake here and against
// PostgresStore in integration_test.go.
func checkSignInRace(t *testing.T, svc *service, store Store, addr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var arrived sync.WaitGroup
	arrived.Add(2)
	svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
		arrived.Done()
		both := make(chan struct{})
		go func() {
			arrived.Wait()
			close(both)
		}()
		select {
		case <-both:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	results := make([]LoginResult, 2)
	errs := make([]error, 2)
	var done sync.WaitGroup
	for i := range results {
		done.Add(1)
		go func() {
			defer done.Done()
			results[i], errs[i] = svc.Login(ctx, LoginRequest{Email: addr, Password: "hunter2"})
		}()
	}
	done.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("sign-in %d: %v", i, err)
		}
		if results[i].Session.Token == "" || results[i].AccessToken == "" {
			t.Fatalf("sign-in %d: result = %+v, want a session and an access token", i, results[i])
		}
	}
	first, second := results[0].Session, results[1].Session
	if first.UserID == "" || first.UserID != second.UserID {
		t.Fatalf("sign-ins got users %q and %q, want one", first.UserID, second.UserID)
	}
	if first.Token == second.Token {
		t.Fatal("both sign-ins got the same session")
	}

	user, err := store.FindUserBySignInAddress(ctx, addr)
	if err != nil {
		t.Fatalf("FindUserBySignInAddress: %v", err)
	}
	if user.ID != first.UserID {
		t.Fatalf("the address belongs to %q, the sign-ins to %q", user.ID, first.UserID)
	}
	accounts, err := store.ListMailAccounts(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListMailAccounts: %v", err)
	}
	if len(accounts) != 1 || !accounts[0].IsPrimary || accounts[0].ID != user.PrimaryAccountID {
		t.Fatalf("accounts = %+v, want one, the primary", accounts)
	}
}

func TestLogin_FirstSignInRace(t *testing.T) {
	svc, fs := newTestService(t, nil)
	checkSignInRace(t, svc, fs, "alice@example.com")
	if n := len(fs.users); n != 1 {
		t.Fatalf("%d users, want one", n)
	}
}
