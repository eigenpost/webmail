package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// countingPush records what credentialStatuses tells push.
type countingPush struct {
	mu       sync.Mutex
	reauths  int
	restored int
}

func (p *countingPush) Reauth(userID, accountID, address string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reauths++
}

func (p *countingPush) Restored(accountID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restored++
}

func TestMailboxInSetupIsNotReadyRatherThanRefused(t *testing.T) {
	store := &identityAccountStore{account: auth.MailAccount{
		ID: "acct-1", OwnerUserID: "user-1", IMAPUsername: "alice@example.org",
		SignInKind: auth.SignInEigenpost, CredentialStatus: auth.CredentialStatusOK,
	}}
	var logs bytes.Buffer
	statuses := newCredentialStatuses(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	push := &countingPush{}
	statuses.store, statuses.push = store, push
	var mu sync.Mutex
	setup := true
	statuses.setup = func(ctx context.Context, userID, accountID string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		return setup, nil
	}
	cfg := imap.SessionConfig{AccountID: "acct-1", Username: "alice@example.org", Token: func(context.Context) (string, error) { return "jwt.setup", nil }}
	refused := &imap.ErrReauthRequired{Err: errors.New("factorrequired")}

	// While setting up, no login is made at all.
	if _, err := statuses.start("user-1", cfg); !errors.Is(err, errSetupPending) {
		t.Fatalf("start: err = %v, want errSetupPending", err)
	}
	var reauth *imap.ErrReauthRequired
	if errors.As(errSetupPending, &reauth) {
		t.Fatal("errSetupPending reads as a refused password")
	}
	if !strings.Contains(logs.String(), "level=DEBUG") || strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("logs = %s; want debug only", logs.String())
	}

	// A login that started before the factor became required and was
	// refused for it marks nothing either.
	mu.Lock()
	setup = false
	mu.Unlock()
	done, err := statuses.start("user-1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	setup = true
	mu.Unlock()
	done(refused)
	if got := store.snapshot().CredentialStatus; got != auth.CredentialStatusOK {
		t.Fatalf("status = %q, want ok", got)
	}
	if push.reauths != 0 {
		t.Fatalf("sign-in-again pushes: %d", push.reauths)
	}

	// Once the factor is set up, a refusal is a refusal again.
	mu.Lock()
	setup = false
	mu.Unlock()
	done, err = statuses.start("user-1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	done(refused)
	if got := store.snapshot().CredentialStatus; got != auth.CredentialStatusNeedsUpdate || push.reauths != 1 {
		t.Fatalf("status = %q, pushes %d; want needs_update and one", got, push.reauths)
	}
}

func TestPasswordLoginsSkipTheSetupCheck(t *testing.T) {
	statuses := newCredentialStatuses(slog.Default())
	statuses.setup = func(ctx context.Context, userID, accountID string) (bool, error) {
		t.Error("asked about setup for a login with a password")
		return true, nil
	}
	if _, err := statuses.start("user-1", imap.SessionConfig{AccountID: "acct-1", Secret: "Alice-password-1"}); err != nil {
		t.Fatalf("start: %v", err)
	}
}
