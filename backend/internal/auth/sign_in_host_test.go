package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

func TestLogin_OnlyAtTheDomainsOwnAddress(t *testing.T) {
	connects := 0
	svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error {
		connects++
		return nil
	})
	WithSignInAddresses(func(domain string) string {
		if domain == "example.com" {
			return "https://mail.example.com"
		}
		return ""
	})(svc)
	ctx := context.Background()

	var wrong *ErrWrongAddress
	_, err := svc.Login(ctx, LoginRequest{Email: "Alice@Example.com", Password: "hunter2", Host: "mail.example.net"})
	if !errors.As(err, &wrong) || wrong.SignInAt != "https://mail.example.com" {
		t.Fatalf("elsewhere: %v", err)
	}
	if connects != 0 {
		t.Fatal("the password was checked before the address")
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: "alice@example.com", Password: "hunter2", Host: "MAIL.example.com"}); err != nil {
		t.Fatalf("at its own address: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "hunter2", Host: "mail.example.net"}); err != nil {
		t.Fatalf("a domain that signs in anywhere: %v", err)
	}
}

// signInAtExampleCom gives example.com its own address and leaves every other
// domain without one.
func signInAtExampleCom(domain string) string {
	if domain == "example.com" {
		return "https://mail.example.com"
	}
	return ""
}

// signInAlsoExampleCom lets example.com also sign in at mail.example.org,
// and names an address for example.org, which has no own one, so it changes
// nothing there.
func signInAlsoExampleCom(domain string) []string {
	switch domain {
	case "example.com":
		return []string{"https://mail.example.org"}
	case "example.org":
		return []string{"https://mail.example.org"}
	}
	return nil
}

// TestLogin_SignInAddressVectors runs every row of the sign-in table: where a
// mailbox may sign in, by its domain's own address, the host the request came
// to and whether the mailbox is an administrator's.
func TestLogin_SignInAddressVectors(t *testing.T) {
	const ownAddress = "https://mail.example.com"
	for _, tc := range []struct {
		name  string
		email string
		host  string
		// known signs the address in once first, so the administrator lookup
		// finds a user; admin then makes that user an administrator.
		known, admin bool
		wantAt       string // "" when the sign-in proceeds to the password
	}{
		{name: "own address, at it, ordinary", email: "alice@example.com", host: "mail.example.com", known: true},
		{name: "own address, at it, administrator", email: "alice@example.com", host: "mail.example.com", known: true, admin: true},
		{name: "own address, at it, host in another case", email: "alice@example.com", host: "MAIL.Example.com", known: true},
		{name: "own address, in its signInAt, ordinary", email: "alice@example.com", host: "mail.example.org", known: true},
		{name: "own address, in its signInAt, never signed in", email: "alice@example.com", host: "Mail.Example.org"},
		{name: "own address, elsewhere, ordinary", email: "alice@example.com", host: "mail.example.net", known: true, wantAt: ownAddress},
		{name: "own address, elsewhere, never signed in", email: "alice@example.com", host: "mail.example.net", wantAt: ownAddress},
		{name: "own address, elsewhere, administrator", email: "alice@example.com", host: "mail.example.net", known: true, admin: true},
		{name: "own address, elsewhere, administrator typed in capitals", email: "Alice@Example.COM", host: "mail.example.net", known: true, admin: true},
		{name: "no own address, ordinary", email: "bob@example.org", host: "mail.example.net", known: true},
		{name: "no own address, administrator", email: "bob@example.org", host: "mail.example.com", known: true, admin: true},
		{name: "no own address, never signed in", email: "bob@example.org", host: "mail.example.com"},
		{name: "no own address, without a host", email: "bob@example.org", host: ""},
		{name: "no own address, without a host, administrator", email: "bob@example.org", host: "", known: true, admin: true},
		// Not a browser: accepting an invitation signs in this way.
		{name: "own address, without a host", email: "alice@example.com", host: "", known: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, fs, conn := newLoginService(t, &fakeResolver{})
			WithSignInAddresses(signInAtExampleCom)(svc)
			WithSignInAlsoAt(signInAlsoExampleCom)(svc)
			ctx := context.Background()
			if tc.known {
				// No host: the first sign-in itself isn't held to an address.
				first, err := svc.Login(ctx, LoginRequest{Email: tc.email, Password: "hunter2"})
				if err != nil {
					t.Fatalf("first sign-in: %v", err)
				}
				fs.mu.Lock()
				u := fs.users[first.Session.UserID]
				u.IsAdministrator = tc.admin
				fs.users[first.Session.UserID] = u
				fs.mu.Unlock()
			}
			before := conn.count()

			_, err := svc.Login(ctx, LoginRequest{Email: tc.email, Password: "hunter2", Host: tc.host})
			if tc.wantAt == "" {
				if err != nil {
					t.Fatalf("Login: %v, want it to proceed", err)
				}
				if conn.count() != before+1 {
					t.Fatalf("connections %d -> %d, want the password checked once", before, conn.count())
				}
				return
			}
			var wrong *ErrWrongAddress
			if !errors.As(err, &wrong) || wrong.SignInAt != tc.wantAt {
				t.Fatalf("Login: %v, want wrong address with signInAt %q", err, tc.wantAt)
			}
			if conn.count() != before {
				t.Fatal("the password was checked before the address was refused")
			}
		})
	}
}

// TestLogin_WrongAddressCountsAgainstTheLimit: the refusal answers whether an
// address is an administrator's, so it is rate-limited like a wrong password.
func TestLogin_WrongAddressCountsAgainstTheLimit(t *testing.T) {
	l := newLimitedService(t, limits(2, 2))
	WithSignInAddresses(signInAtExampleCom)(l.svc)
	login := func() error {
		_, err := l.svc.Login(context.Background(), LoginRequest{Email: "alice@example.com", Password: "hunter2", Host: "mail.example.net", ClientIP: ip1})
		return err
	}
	var wrong *ErrWrongAddress
	for i := range 2 {
		if err := login(); !errors.As(err, &wrong) {
			t.Fatalf("attempt %d: %v, want wrong address", i+1, err)
		}
	}
	wantTooMany(t, login(), 15*time.Minute)
	if n := l.conn.count(); n != 0 {
		t.Fatalf("%d connections, want none", n)
	}
}

// lookupFailStore fails the sign-in address lookup while err is set.
type lookupFailStore struct {
	*fakeStore
	err error
}

func (s *lookupFailStore) FindUserBySignInAddress(ctx context.Context, address string) (User, error) {
	if s.err != nil {
		return User{}, s.err
	}
	return s.fakeStore.FindUserBySignInAddress(ctx, address)
}

// TestLogin_AdministratorLookupFailureIsNotCounted: a database failure isn't
// the person's, so the attempt is handed back, and it isn't passed off as a
// wrong address either.
func TestLogin_AdministratorLookupFailureIsNotCounted(t *testing.T) {
	l := newLimitedService(t, limits(1, 1))
	WithSignInAddresses(signInAtExampleCom)(l.svc)
	dbDown := errors.New("database down")
	store := &lookupFailStore{fakeStore: l.fs, err: dbDown}
	l.svc.store = store
	login := func() error {
		_, err := l.svc.Login(context.Background(), LoginRequest{Email: "alice@example.com", Password: "hunter2", Host: "mail.example.net", ClientIP: ip1})
		return err
	}
	var wrong *ErrWrongAddress
	for i := range 3 {
		err := login()
		if !errors.Is(err, dbDown) || errors.As(err, &wrong) {
			t.Fatalf("attempt %d: %v, want the lookup's error", i+1, err)
		}
	}
	// None of those counted: the one attempt allowed is still there.
	store.err = nil
	if err := login(); !errors.As(err, &wrong) {
		t.Fatalf("after the failures: %v, want wrong address", err)
	}
	wantTooMany(t, login(), 15*time.Minute)
	if n := l.conn.count(); n != 0 {
		t.Fatalf("%d connections, want none", n)
	}
}
