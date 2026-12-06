package auth

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// seedUsers puts people straight into the fake store: id to address, the
// first administrators.
func seedUsers(fs *fakeStore, admins []string, people map[string]string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for id, address := range people {
		a := address
		fs.users[id] = User{ID: id, SignInAddress: &a, IsAdministrator: false, CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	}
	for _, id := range admins {
		u := fs.users[id]
		u.IsAdministrator = true
		fs.users[id] = u
	}
}

func TestListUsersAndAdministratorRole(t *testing.T) {
	svc, fs := newTestService(t, nil)
	ctx := context.Background()
	seedUsers(fs, []string{"u-alice"}, map[string]string{"u-alice": "alice@example.org", "u-bob": "bob@example.org", "u-carol": "carol@example.org"})
	fs.twoFactor["u-bob"] = TwoFactorCredential{UserID: "u-bob", TOTPSecretEncrypted: []byte("sealed")}

	if _, err := svc.ListUsers(ctx, "u-bob"); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("a non-administrator listed users: %v", err)
	}
	users, err := svc.ListUsers(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range users {
		got = append(got, u.Address)
	}
	if !reflect.DeepEqual(got, []string{"alice@example.org", "bob@example.org", "carol@example.org"}) || !users[1].TwoFactor || users[2].TwoFactor {
		t.Errorf("users = %+v", users)
	}

	if _, err := svc.SetAdministrator(ctx, "u-alice", "u-alice", false); !errors.Is(err, ErrLastAdministrator) {
		t.Errorf("the last administrator stepped down: %v", err)
	}
	if _, err := svc.SetAdministrator(ctx, "u-bob", "u-bob", true); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("a non-administrator made themselves one: %v", err)
	}
	if _, err := svc.SetAdministrator(ctx, "u-alice", "u-nobody", true); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown person: %v", err)
	}
	carol, err := svc.SetAdministrator(ctx, "u-alice", "u-carol", true)
	if err != nil || !carol.IsAdministrator || *carol.SignInAddress != "carol@example.org" {
		t.Fatalf("grant = %+v, %v", carol, err)
	}
	// Administrators come first.
	users, err = svc.ListUsers(ctx, "u-carol")
	if err != nil || users[0].Address != "alice@example.org" || users[1].Address != "carol@example.org" || users[2].Address != "bob@example.org" {
		t.Errorf("users = %+v, %v", users, err)
	}
	if _, err := svc.SetAdministrator(ctx, "u-carol", "u-alice", false); err != nil {
		t.Errorf("revoke with another administrator left: %v", err)
	}
	if err := svc.RequireAdministrator(ctx, "u-alice"); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("alice is still an administrator: %v", err)
	}
}
