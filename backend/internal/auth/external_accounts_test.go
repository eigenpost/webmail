package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// fakeExternal refuses the addresses it names and records what it was
// asked.
type fakeExternal struct {
	mu       sync.Mutex
	noSignIn map[string]bool   // address -> refused sign-in
	noAdd    map[string]string // address -> service refusing the add
	signedIn []string
	asked    int
}

func (f *fakeExternal) SignInAllowed(_ context.Context, address string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	f.signedIn = append(f.signedIn, address)
	return !f.noSignIn[address]
}

func (f *fakeExternal) AddRefused(_ context.Context, address string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return f.noAdd[address]
}

func (f *fakeExternal) questions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

// A password sign-in an outside service's rule refuses answers as the
// sign-in lists do, before any lookup or connection, and is asked about the
// normalised address.
func TestLogin_ExternalAccounts(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	ext := &fakeExternal{noSignIn: map[string]bool{"alice@example.com": true}}
	svc.external = ext

	_, err := svc.Login(context.Background(), LoginRequest{Email: "Alice@Example.com", Password: "hunter2", Host: "mail.example.org"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if res.calls() != 0 || conn.count() != 0 || userCount(fs) != 0 {
		t.Errorf("resolved %d, connected %d, users %d; want none", res.calls(), conn.count(), userCount(fs))
	}
	if len(ext.signedIn) != 1 || ext.signedIn[0] != "alice@example.com" {
		t.Errorf("addresses asked = %v", ext.signedIn)
	}

	// Another address signs in.
	if _, err := svc.Login(context.Background(), LoginRequest{Email: "bob@example.com", Password: "hunter2", Host: "mail.example.org"}); err != nil {
		t.Fatalf("Login(bob): %v", err)
	}

	// The lists come first: an address they refuse never reaches the rules.
	svc.lists = signInLists(t, `signin: {block: ["carol@example.com"]}`)
	before := ext.questions()
	if _, err := svc.Login(context.Background(), LoginRequest{Email: "carol@example.com", Password: "hunter2"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login(carol) error = %v", err)
	}
	if ext.questions() != before {
		t.Error("the rules were asked about an address the lists refuse")
	}
}

// Narrowing a service never signs anyone out: a session already open stays.
func TestCurrentUser_ExternalAccountsNotChecked(t *testing.T) {
	svc, _, _ := newLoginService(t, &fakeResolver{})
	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatal(err)
	}
	svc.external = &fakeExternal{noSignIn: map[string]bool{"alice@example.com": true}}
	if _, err := svc.CurrentUser(context.Background(), result.Session.Token); err != nil {
		t.Errorf("CurrentUser after the rule changed: %v", err)
	}
}

// Adding an account of a service turned off for adding is refused with the
// service, before any lookup or connection, in both shapes.
func TestAddAccount_ExternalAccounts(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID
	svc.external = &fakeExternal{noAdd: map[string]string{"alice@example.org": "yahoo"}}
	resolvedBefore, connectedBefore := res.calls(), conn.count()

	_, err = svc.AddAccountByAddress(context.Background(), userID, "Alice@example.org", "hunter3")
	var off *ErrExternalAccountOff
	if !errors.As(err, &off) || off.Service != "yahoo" {
		t.Fatalf("AddAccountByAddress error = %v, want yahoo turned off", err)
	}
	_, err = svc.AddAccount(context.Background(), userID, sampleAccountConfig())
	if !errors.As(err, &off) || off.Service != "yahoo" {
		t.Fatalf("AddAccount error = %v, want yahoo turned off", err)
	}
	if res.calls() != resolvedBefore || conn.count() != connectedBefore {
		t.Errorf("resolved %d, connected %d after the refusals", res.calls()-resolvedBefore, conn.count()-connectedBefore)
	}
	accounts, err := fs.ListMailAccounts(context.Background(), userID)
	if err != nil || len(accounts) != 1 {
		t.Errorf("accounts = %d (%v), want only the primary", len(accounts), err)
	}

	// The add-account lists answer first.
	svc.addAccountLists = signInLists(t, `addAccount: {block: ["example.org"]}`)
	if _, err := svc.AddAccountByAddress(context.Background(), userID, "alice@example.org", "hunter3"); !errors.Is(err, ErrAccountNotAllowed) {
		t.Errorf("with the lists refusing too: %v", err)
	}
}
