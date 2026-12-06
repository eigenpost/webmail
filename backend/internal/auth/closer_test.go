package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// fakeCloser records ConnectionCloser calls.
type fakeCloser struct {
	accounts []string
	users    []string
	err      error
}

func (f *fakeCloser) CloseAccount(ctx context.Context, accountID string) error {
	f.accounts = append(f.accounts, accountID)
	return f.err
}

func (f *fakeCloser) CloseUser(ctx context.Context, userID string) error {
	f.users = append(f.users, userID)
	return f.err
}

func newServiceWithCloser(t *testing.T, closer *fakeCloser) (*service, string, string) {
	t.Helper()
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	svc.closer = closer
	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	added, err := svc.AddAccount(context.Background(), login.Session.UserID, sampleAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}
	return svc, login.Session.Token, added.ID
}

func TestConnectionCloser_UpdateCredentialsClosesAccount(t *testing.T) {
	closer := &fakeCloser{}
	svc, token, accountID := newServiceWithCloser(t, closer)
	sess, _ := svc.store.GetSession(context.Background(), token)

	if err := svc.UpdateCredentials(context.Background(), sess.UserID, accountID, sampleAccountConfig()); err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	if len(closer.accounts) != 1 || closer.accounts[0] != accountID {
		t.Fatalf("CloseAccount calls = %v, want [%s]", closer.accounts, accountID)
	}
}

func TestConnectionCloser_FailedUpdateClosesNothing(t *testing.T) {
	closer := &fakeCloser{}
	svc, token, accountID := newServiceWithCloser(t, closer)
	sess, _ := svc.store.GetSession(context.Background(), token)
	svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error { return errors.New("rejected") }

	if err := svc.UpdateCredentials(context.Background(), sess.UserID, accountID, sampleAccountConfig()); err == nil {
		t.Fatal("UpdateCredentials with rejected credentials = nil, want an error")
	}
	if len(closer.accounts) != 0 {
		t.Fatalf("CloseAccount calls = %v after a rejected update, want none", closer.accounts)
	}
}

func TestConnectionCloser_RemoveAccountClosesAccount(t *testing.T) {
	closer := &fakeCloser{}
	svc, token, accountID := newServiceWithCloser(t, closer)
	sess, _ := svc.store.GetSession(context.Background(), token)

	if err := svc.RemoveAccount(context.Background(), sess.UserID, accountID); err != nil {
		t.Fatalf("RemoveAccount: %v", err)
	}
	if len(closer.accounts) != 1 || closer.accounts[0] != accountID {
		t.Fatalf("CloseAccount calls = %v, want [%s]", closer.accounts, accountID)
	}
}

func TestConnectionCloser_LogoutClosesUser(t *testing.T) {
	closer := &fakeCloser{}
	svc, token, _ := newServiceWithCloser(t, closer)
	sess, _ := svc.store.GetSession(context.Background(), token)

	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if len(closer.users) != 1 || closer.users[0] != sess.UserID {
		t.Fatalf("CloseUser calls = %v, want [%s]", closer.users, sess.UserID)
	}
	// Logging out an already-ended session closes nothing more.
	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("second Logout: %v", err)
	}
	if len(closer.users) != 1 {
		t.Fatalf("CloseUser calls = %v after a repeated logout, want one", closer.users)
	}
}

func TestConnectionCloser_ErrorDoesNotFailAction(t *testing.T) {
	closer := &fakeCloser{err: errors.New("pool unavailable")}
	svc, token, accountID := newServiceWithCloser(t, closer)
	sess, _ := svc.store.GetSession(context.Background(), token)

	if err := svc.UpdateCredentials(context.Background(), sess.UserID, accountID, sampleAccountConfig()); err != nil {
		t.Fatalf("UpdateCredentials with a failing closer = %v, want nil", err)
	}
	if err := svc.RemoveAccount(context.Background(), sess.UserID, accountID); err != nil {
		t.Fatalf("RemoveAccount with a failing closer = %v, want nil", err)
	}
	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("Logout with a failing closer = %v, want nil", err)
	}
}
