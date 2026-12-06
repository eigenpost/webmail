package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

var errRejected = errors.New("imap: LOGIN rejected")

// limitedService is a sign-in service with failure limits on a fake clock,
// counting store lookups, resolver calls and IMAP connections.
type limitedService struct {
	svc   *service
	fs    *fakeStore
	store *countingStore
	res   *fakeResolver
	conn  *recordingConnect
	clock *fakeClock
}

func newLimitedService(t *testing.T, limits config.Limits) *limitedService {
	t.Helper()
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	store := &countingStore{fakeStore: fs}
	svc.store = store
	clock := newFakeClock()
	svc.now = clock.now
	WithLimits(limits)(svc)
	return &limitedService{svc: svc, fs: fs, store: store, res: res, conn: conn, clock: clock}
}

// work is how much a Login did: lookups, resolver calls, connections.
func (l *limitedService) work() [3]int {
	return [3]int{l.store.lookups(), l.res.calls(), l.conn.count()}
}

func (l *limitedService) login(email string, ip netip.Addr) error {
	_, err := l.svc.Login(context.Background(), LoginRequest{Email: email, Password: "hunter2", ClientIP: ip})
	return err
}

func wantTooMany(t *testing.T, err error, wait time.Duration) {
	t.Helper()
	var tooMany *ErrTooManyAttempts
	if !errors.As(err, &tooMany) {
		t.Fatalf("error = %v, want *ErrTooManyAttempts", err)
	}
	if tooMany.RetryAfter != wait {
		t.Fatalf("RetryAfter = %v, want %v", tooMany.RetryAfter, wait)
	}
}

var (
	ip1 = netip.MustParseAddr("192.0.2.1")
	ip2 = netip.MustParseAddr("198.51.100.2")
)

func limits(signIn, twoFactor int) config.Limits {
	return config.Limits{
		SignIn:    config.Limit{Attempts: signIn, Window: 15 * time.Minute},
		TwoFactor: config.Limit{Attempts: twoFactor, Window: 15 * time.Minute},
	}
}

// TestLoginLimit: every kind of sign-in failure counts; at the limit the
// next attempt is refused with the time until the oldest failure leaves,
// before any lookup, resolve or connection.
func TestLoginLimit(t *testing.T) {
	tests := []struct {
		name  string
		setup func(l *limitedService)
		email string
	}{
		{name: "wrong password", setup: func(l *limitedService) { l.conn.err = errRejected }, email: "alice@example.com"},
		{name: "refused by the lists", setup: func(l *limitedService) { l.svc.access = signInLists(t, blockAlice) }, email: "alice@example.com"},
		{name: "no servers found", setup: func(l *limitedService) { l.res.discoverNone = true }, email: "alice@example.com"},
		{name: "invalid address (the IP only)", setup: func(*limitedService) {}, email: "not an address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLimitedService(t, limits(5, 5))
			tt.setup(l)
			for i := range 5 {
				if err := l.login(tt.email, ip1); !errors.Is(err, ErrInvalidCredentials) {
					t.Fatalf("attempt %d: error = %v, want ErrInvalidCredentials", i+1, err)
				}
				l.clock.advance(time.Minute)
			}
			// Failures at 0..4 min, now 5 min: the first leaves in 10 min.
			before := l.work()
			wantTooMany(t, l.login(tt.email, ip1), 10*time.Minute)
			if after := l.work(); after != before {
				t.Fatalf("work (lookups, resolves, connections) went from %v to %v on a refused attempt", before, after)
			}
			// The client is over the limit for any address.
			wantTooMany(t, l.login("bob@example.org", ip1), 10*time.Minute)

			l.clock.advance(10 * time.Minute)
			if err := l.login(tt.email, ip1); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("after the wait: error = %v, want ErrInvalidCredentials", err)
			}
		})
	}
}

// TestLoginLimitPerAddressAndPerIP: the address is counted across clients,
// the client across addresses.
func TestLoginLimitPerAddressAndPerIP(t *testing.T) {
	l := newLimitedService(t, limits(3, 3))
	l.conn.err = errRejected
	for i := range 3 {
		ip := netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 1)})
		if err := l.login("alice@example.com", ip); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("alice from %s: %v", ip, err)
		}
	}
	wantTooMany(t, l.login("alice@example.com", netip.MustParseAddr("2001:db8::1")), 15*time.Minute)
	// Each of those clients has one failure: bob gets in from one.
	l.conn.err = nil
	if err := l.login("bob@example.com", netip.MustParseAddr("203.0.113.1")); err != nil {
		t.Fatalf("bob: %v", err)
	}

	// One client failing on many addresses is refused too.
	l.conn.err = errRejected
	for _, a := range []string{"carol@example.net", "dave@example.net", "erin@example.net"} {
		if err := l.login(a, ip2); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("%s: %v", a, err)
		}
	}
	wantTooMany(t, l.login("frank@example.net", ip2), 15*time.Minute)
	// An IPv4-mapped IPv6 address is the same client.
	wantTooMany(t, l.login("frank@example.net", netip.AddrFrom16(ip2.As16())), 15*time.Minute)
}

// TestLoginLimitSuccessResetsAddress: a correct password clears the
// address's count, not the client's.
func TestLoginLimitSuccessResetsAddress(t *testing.T) {
	l := newLimitedService(t, limits(3, 3))
	l.conn.err = errRejected
	for range 2 {
		if err := l.login("alice@example.com", ip1); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	l.conn.err = nil
	if err := l.login("alice@example.com", ip1); err != nil {
		t.Fatalf("correct password: %v", err)
	}
	// ip1 keeps its 2 failures: one more and it is refused.
	l.conn.err = errRejected
	if err := l.login("bob@example.com", ip1); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	wantTooMany(t, l.login("carol@example.com", ip1), 15*time.Minute)

	// alice starts over: three failures from other clients before refusal.
	for i := range 3 {
		ip := netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 10)})
		if err := l.login("alice@example.com", ip); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("alice failure %d after the reset: %v", i+1, err)
		}
	}
	wantTooMany(t, l.login("alice@example.com", netip.MustParseAddr("203.0.113.99")), 15*time.Minute)
}

// TestLoginLimitNotCountedFailures: an unreachable server is not the
// person's failure.
func TestLoginLimitNotCountedFailures(t *testing.T) {
	l := newLimitedService(t, limits(2, 2))
	l.conn.err = &imap.ErrUnavailable{Err: errors.New("connection refused")}
	for i := range 5 {
		var unavailable *imap.ErrUnavailable
		if err := l.login("alice@example.com", ip1); !errors.As(err, &unavailable) {
			t.Fatalf("attempt %d: error = %v, want *imap.ErrUnavailable", i+1, err)
		}
	}
}

// TestLoginLimitDisabled: attempts 0 never refuses.
func TestLoginLimitDisabled(t *testing.T) {
	l := newLimitedService(t, limits(0, 0))
	l.conn.err = errRejected
	for i := range 30 {
		if err := l.login("alice@example.com", ip1); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: error = %v, want ErrInvalidCredentials", i+1, err)
		}
	}
}

// TestLoginLimitConcurrent: concurrent wrong passwords for one address let
// exactly the limit through to the server. Run with -race.
func TestLoginLimitConcurrent(t *testing.T) {
	l := newLimitedService(t, limits(5, 5))
	l.conn.err = errRejected
	var wg sync.WaitGroup
	var mu sync.Mutex
	counts := map[string]int{}
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ip := netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)})
			err := l.login("alice@example.com", ip)
			var tooMany *ErrTooManyAttempts
			kind := fmt.Sprintf("other: %v", err)
			switch {
			case errors.Is(err, ErrInvalidCredentials):
				kind = "invalid"
			case errors.As(err, &tooMany):
				kind = "too many"
			}
			mu.Lock()
			counts[kind]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if counts["invalid"] != 5 || counts["too many"] != 35 || len(counts) != 2 {
		t.Fatalf("results = %v, want 5 invalid and 35 too many", counts)
	}
	if n := l.conn.count(); n != 5 {
		t.Fatalf("IMAP connections = %d, want 5", n)
	}
}

// twoFactorUser signs alice in once and turns two-factor on; it returns the
// TOTP secret and the recovery codes.
func twoFactorUser(t *testing.T, l *limitedService) (secret string, recovery []string) {
	t.Helper()
	userID, secret := loginAndEnrollTwoFactor(t, l.svc)
	recovery, err := l.svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret))
	if err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	return secret, recovery
}

func pendingToken(t *testing.T, l *limitedService, ip netip.Addr) string {
	t.Helper()
	err := l.login("alice@example.com", ip)
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}
	return twoFactor.PendingLoginToken
}

// TestTwoFactorLimit: wrong codes, TOTP or recovery, count; at the limit the
// next attempt is refused even with a right code, and the pending sign-in is
// cancelled. After the wait, signing in again works.
func TestTwoFactorLimit(t *testing.T) {
	l := newLimitedService(t, limits(5, 5))
	secret, recovery := twoFactorUser(t, l)
	token := pendingToken(t, l, ip1)

	wrong := []string{"000000", "abcd-efgh", "111111", "zzzz-zzzz", "222222"}
	for i, code := range wrong {
		if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, code, ip1); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("wrong code %d: error = %v, want ErrInvalidCredentials", i+1, err)
		}
		l.clock.advance(30 * time.Second)
	}
	// Wrong codes at 0..2 min, now 2.5 min: the first leaves in 12.5 min.
	_, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, recovery[0], ip1)
	wantTooMany(t, err, 12*time.Minute+30*time.Second)
	if _, ok := l.svc.lookupPendingLogin(token); ok {
		t.Fatal("pending login still there after the limit, want cancelled")
	}

	// A new pending sign-in from another client is still refused for
	// alice's address until the wait is over.
	token = pendingToken(t, l, ip2)
	_, err = l.svc.CompleteTwoFactorLogin(context.Background(), token, currentTOTPCode(t, secret), ip2)
	wantTooMany(t, err, 12*time.Minute+30*time.Second)

	l.clock.advance(12*time.Minute + 30*time.Second)
	token = pendingToken(t, l, ip2)
	// The refused recovery code wasn't used up.
	if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, recovery[0], ip2); err != nil {
		t.Fatalf("recovery code after the wait: %v", err)
	}
}

// TestTwoFactorLimitPerIP: one client's wrong codes count across pending
// sign-ins; a right code doesn't clear the client's count.
func TestTwoFactorLimitPerIP(t *testing.T) {
	l := newLimitedService(t, limits(10, 2))
	secret, _ := twoFactorUser(t, l)

	token := pendingToken(t, l, ip1)
	if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, "000000", ip1); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, currentTOTPCode(t, secret), ip1); err != nil {
		t.Fatalf("right code: %v", err)
	}
	// The address starts over, ip1 keeps its one wrong code.
	token = pendingToken(t, l, ip1)
	if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, "000000", ip1); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	_, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, currentTOTPCode(t, secret), ip1)
	wantTooMany(t, err, 15*time.Minute)
}

// TestTwoFactorLimitDisabled: attempts 0 never refuses.
func TestTwoFactorLimitDisabled(t *testing.T) {
	l := newLimitedService(t, limits(5, 0))
	secret, _ := twoFactorUser(t, l)
	token := pendingToken(t, l, ip1)
	for i := range 20 {
		if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, "000000", ip1); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("wrong code %d: error = %v, want ErrInvalidCredentials", i+1, err)
		}
	}
	if _, err := l.svc.CompleteTwoFactorLogin(context.Background(), token, currentTOTPCode(t, secret), ip1); err != nil {
		t.Fatalf("right code: %v", err)
	}
}

// TestIPKey is docs/api/server-config.md#test-vectors-client-key, plus what can't be a key.
func TestIPKey(t *testing.T) {
	tests := []struct {
		client string
		want   string
	}{
		{client: "192.0.2.7", want: "ip:192.0.2.7"},
		{client: "::ffff:192.0.2.7", want: "ip:192.0.2.7"},
		{client: "2001:db8:1:2:aaaa::1", want: "ip:2001:db8:1:2::/64"},
		{client: "2001:db8:1:2:bbbb::9", want: "ip:2001:db8:1:2::/64"},
		{client: "2001:db8:1:3::1", want: "ip:2001:db8:1:3::/64"},
		{client: "fe80::1%eth0", want: "ip:fe80::/64"},
	}
	for _, tt := range tests {
		t.Run(tt.client, func(t *testing.T) {
			if got := ipKey(netip.MustParseAddr(tt.client)); got != tt.want {
				t.Fatalf("ipKey(%s) = %q, want %q", tt.client, got, tt.want)
			}
		})
	}
	t.Run("no address", func(t *testing.T) {
		if got := ipKey(netip.Addr{}); got != "" {
			t.Fatalf("ipKey(zero) = %q, want none", got)
		}
	})
}

// TestLoginLimitSharedAcrossThePrefix: one IPv6 /64 is one client; another
// /64, and an IPv4 address in its mapped and plain forms, are counted apart.
func TestLoginLimitSharedAcrossThePrefix(t *testing.T) {
	tests := []struct {
		name    string
		failing []string
		next    string
		refused bool
	}{
		{name: "same /64", failing: []string{"2001:db8:1:2:aaaa::1", "2001:db8:1:2:bbbb::9"}, next: "2001:db8:1:2:cccc::3", refused: true},
		{name: "another /64", failing: []string{"2001:db8:1:2:aaaa::1", "2001:db8:1:2:bbbb::9"}, next: "2001:db8:1:3::1"},
		{name: "IPv4 and its mapped form are one client", failing: []string{"192.0.2.7", "::ffff:192.0.2.7"}, next: "192.0.2.7", refused: true},
		{name: "IPv4 stays per address", failing: []string{"192.0.2.7", "192.0.2.7"}, next: "192.0.2.8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLimitedService(t, limits(2, 2))
			l.conn.err = errRejected
			for i, client := range tt.failing {
				email := fmt.Sprintf("user%d@example.com", i)
				if err := l.login(email, netip.MustParseAddr(client)); !errors.Is(err, ErrInvalidCredentials) {
					t.Fatalf("%s from %s: %v", email, client, err)
				}
			}
			err := l.login("bob@example.com", netip.MustParseAddr(tt.next))
			if tt.refused {
				wantTooMany(t, err, 15*time.Minute)
			} else if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("from %s: error = %v, want it to reach the server", tt.next, err)
			}
		})
	}
}
