package auth

import (
	"context"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// configuredSieve is a SieveLocator whose configuration names a Sieve server
// beside one IMAP host, and that fails the test if it is asked to look.
type configuredSieve struct {
	t        *testing.T
	imapHost string
}

func (c configuredSieve) Sieve(context.Context, string, string) (config.Endpoint, bool) {
	c.t.Error("the account summary went looking for a Sieve server")
	return config.Endpoint{}, false
}

func (c configuredSieve) ConfiguredSieve(imapHost string) bool { return imapHost == c.imapHost }

// Whether an account has filters follows what discovery stored or the
// configuration names, for every kind of server, without looking again.
func TestAccountSummaryServerSieve(t *testing.T) {
	svc, _ := newTestService(t, nil)
	svc.sieve = NewSieveFinder(nil, configuredSieve{t: t, imapHost: "imap.example.net"})
	WithBundled("mail.example.org", false, nil)(svc)

	sieveHost := "sieve.example.com"
	for _, tc := range []struct {
		name    string
		account MailAccount
		want    bool
	}{
		{"nothing found", MailAccount{IMAPHost: "imap.example.com"}, true},
		{"found and stored", MailAccount{IMAPHost: "imap.example.com", SieveHost: &sieveHost}, false},
		{"configured", MailAccount{IMAPHost: "imap.example.net"}, false},
		{"bundled without sieve", MailAccount{IMAPHost: "mail.example.org", SieveHost: &sieveHost}, true},
		{"provider says so by its kind", MailAccount{IMAPHost: "imap.example.com", SignInKind: SignInGoogle}, false},
	} {
		if got := svc.toAccountSummary(tc.account).NoServerSieve; got != tc.want {
			t.Errorf("%s: NoServerSieve = %v, want %v", tc.name, got, tc.want)
		}
	}

	svc.bundledSieve = true
	if svc.toAccountSummary(MailAccount{IMAPHost: "mail.example.org"}).NoServerSieve {
		t.Error("a bundled server with Sieve reports none")
	}
	// Without a finder nothing is found, so only stored settings count.
	svc.sieve = nil
	if !svc.toAccountSummary(MailAccount{IMAPHost: "imap.example.net"}).NoServerSieve {
		t.Error("without a finder, an account with nothing stored reports filters")
	}
}

// foundSieve finds a Sieve server for every account and reports each one
// it stores, with the domain it was asked about.
type foundSieve struct {
	stored chan string
}

func (f foundSieve) Sieve(_ context.Context, domain, _ string) (config.Endpoint, bool) {
	return config.Endpoint{Host: "sieve." + domain, Port: 4190, TLS: config.StartTLS}, true
}

func (foundSieve) ConfiguredSieve(string) bool { return false }

func (f foundSieve) SetMailAccountSieve(_ context.Context, _, accountID string, account MailAccount) error {
	f.stored <- accountID + " " + *account.SieveHost
	return nil
}

// Signing in looks again for the Sieve servers of every account without
// one, not only the primary's, without the sign-in waiting for the others.
func TestSignInRefreshesEveryAccountsSieve(t *testing.T) {
	svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	background, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	svc.background = background
	ctx := context.Background()

	login, err := svc.Login(ctx, sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	// Added while nothing looked for Sieve servers, as on a server that
	// gained ManageSieve later.
	added, err := svc.AddAccount(ctx, login.Session.UserID, sampleAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	finder := foundSieve{stored: make(chan string, 4)}
	svc.sieve = NewSieveFinder(finder, finder)
	if _, err := svc.Login(ctx, sampleLoginRequest()); err != nil {
		t.Fatalf("Login again: %v", err)
	}
	want := map[string]bool{}
	accounts, err := svc.ListAccounts(ctx, login.Session.UserID)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	for _, a := range accounts {
		host := "sieve.example.org"
		if a.IsPrimary {
			host = "sieve.example.com"
		}
		want[a.ID+" "+host] = true
	}
	if len(want) != 2 || !want[added.ID+" sieve.example.org"] {
		t.Fatalf("accounts = %+v", accounts)
	}
	for range 2 {
		select {
		case got := <-finder.stored:
			if !want[got] {
				t.Errorf("stored %q, want one of %v", got, want)
			}
			delete(want, got)
		case <-time.After(5 * time.Second):
			t.Fatalf("not looked for: %v", want)
		}
	}
	// Once an hour at most: signing in again doesn't look again.
	if _, err := svc.Login(ctx, sampleLoginRequest()); err != nil {
		t.Fatalf("Login a third time: %v", err)
	}
	select {
	case got := <-finder.stored:
		t.Errorf("looked again within the hour: %s", got)
	case <-time.After(100 * time.Millisecond):
	}
}
