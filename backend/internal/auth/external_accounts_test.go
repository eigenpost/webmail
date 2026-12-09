package auth

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// fakeAccess refuses the addresses it names and records what it was asked.
type fakeAccess struct {
	mu       sync.Mutex
	noSignIn map[string]bool   // address -> refused sign-in
	noAdd    map[string]string // address -> service refusing the add ("" for another rule)
	// undecided are the refused addresses the rules can't decide yet.
	undecided map[string]bool
	signedIn  []string
	services  []string
	adders    []string
}

func (f *fakeAccess) SignIn(_ context.Context, address, service string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signedIn = append(f.signedIn, address)
	f.services = append(f.services, service)
	return !f.noSignIn[address]
}

func (f *fakeAccess) StillSignedIn(_ context.Context, address string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.noSignIn[address]
}

func (f *fakeAccess) SignInUndecided(_ context.Context, address, _ string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.undecided[address]
}

func (f *fakeAccess) MayAdd(_ context.Context, adder, address, service string) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adders = append(f.adders, adder)
	f.services = append(f.services, service)
	by, refused := f.noAdd[address]
	return !refused, by
}

// A password sign-in the rules refuse is invalid_credentials before any
// lookup or connection, and the rules are asked about the normalised address
// with no service known.
func TestLogin_AccessRules(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	rules := &fakeAccess{noSignIn: map[string]bool{"alice@example.com": true}}
	svc.access = rules

	_, err := svc.Login(context.Background(), LoginRequest{Email: "Alice@Example.com", Password: "hunter2", Host: "mail.example.org"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if res.calls() != 0 || conn.count() != 0 || userCount(fs) != 0 {
		t.Errorf("resolved %d, connected %d, users %d; want none", res.calls(), conn.count(), userCount(fs))
	}
	if len(rules.signedIn) != 1 || rules.signedIn[0] != "alice@example.com" || rules.services[0] != "" {
		t.Errorf("asked %v with services %v", rules.signedIn, rules.services)
	}
	if _, err := svc.Login(context.Background(), LoginRequest{Email: "bob@example.com", Password: "hunter2", Host: "mail.example.org"}); err != nil {
		t.Fatalf("Login(bob): %v", err)
	}
}

// A sign-in the rules can't decide yet, the bundled server's domains not
// being read, says the mail server isn't answering, never that the password
// is wrong, and goes no further.
func TestLogin_AccessRulesUndecided(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	svc.access = &fakeAccess{noSignIn: map[string]bool{"alice@example.com": true}, undecided: map[string]bool{"alice@example.com": true}}

	_, err := svc.Login(context.Background(), sampleLoginRequest())
	var unavailable *imap.ErrUnavailable
	if !errors.As(err, &unavailable) || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want the server unavailable", err)
	}
	if res.calls() != 0 || conn.count() != 0 || userCount(fs) != 0 {
		t.Errorf("resolved %d, connected %d, users %d; want none", res.calls(), conn.count(), userCount(fs))
	}
}

// A person the rules now refuse is signed out on their next request.
func TestCurrentUser_AccessRulesSignOut(t *testing.T) {
	svc, _, _ := newLoginService(t, &fakeResolver{})
	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatal(err)
	}
	svc.access = &fakeAccess{noSignIn: map[string]bool{"alice@example.com": true}}
	if _, err := svc.CurrentUser(context.Background(), result.Session.Token); !errors.Is(err, ErrSignInRefused) {
		t.Errorf("CurrentUser after the rule changed: %v, want ErrSignInRefused", err)
	}
}

// Adding an account a service's rule refuses is refused with the service,
// one another rule refuses with account_not_allowed, before any lookup or
// connection, in both shapes.
func TestAddAccount_AccessRules(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID
	rules := &fakeAccess{noAdd: map[string]string{"alice@example.org": "yahoo"}}
	svc.access = rules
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
	// Who adds is asked about by the address they signed in with: their
	// domain may have an add list of its own.
	if len(rules.adders) != 2 || rules.adders[0] != "alice@example.com" || rules.adders[1] != "alice@example.com" {
		t.Errorf("adders = %v, want the person's sign-in address", rules.adders)
	}
	if res.calls() != resolvedBefore || conn.count() != connectedBefore {
		t.Errorf("resolved %d, connected %d after the refusals", res.calls()-resolvedBefore, conn.count()-connectedBefore)
	}
	accounts, err := fs.ListMailAccounts(context.Background(), userID)
	if err != nil || len(accounts) != 1 {
		t.Errorf("accounts = %d (%v), want only the primary", len(accounts), err)
	}

	svc.access = &fakeAccess{noAdd: map[string]string{"alice@example.org": ""}}
	if _, err := svc.AddAccountByAddress(context.Background(), userID, "alice@example.org", "hunter3"); !errors.Is(err, ErrAccountNotAllowed) {
		t.Errorf("refused by another rule: %v", err)
	}
}
