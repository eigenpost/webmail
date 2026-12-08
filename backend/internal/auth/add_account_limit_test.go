package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAddressKeyDropsTag: an address with a +tag counts as the address
// without it, so new tags don't start new counts.
func TestAddressKeyDropsTag(t *testing.T) {
	for in, want := range map[string]string{
		"alice@example.com":         "address:alice@example.com",
		"alice+1@example.com":       "address:alice@example.com",
		"alice+news+x@example.com":  "address:alice@example.com",
		"+alice@example.com":        "address:+alice@example.com",
		"not an address":            "address:not an address",
		"alice.smith+a@example.org": "address:alice.smith@example.org",
	} {
		if got := addressKey(in); got != want {
			t.Errorf("addressKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLoginLimitIgnoresTag: failures under different tags count against one
// address.
func TestLoginLimitIgnoresTag(t *testing.T) {
	l := newLimitedService(t, limits(3, 3))
	l.conn.err = errRejected
	for i, a := range []string{"alice+1@example.com", "alice+2@example.com", "alice@example.com"} {
		ip := ip1
		if i%2 == 1 {
			ip = ip2
		}
		if err := l.login(a, ip); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("%s: %v", a, err)
		}
	}
	wantTooMany(t, l.login("alice+3@example.com", ip1.Next()), 15*time.Minute)
}

func (l *limitedService) add(userID, email string) error {
	_, err := l.svc.AddAccountByAddress(context.Background(), userID, email, "hunter2")
	return err
}

// TestAddAccountLimit: adding a mailbox with a wrong password counts under the
// sign-in limit, per mailbox and per signed-in person, before any resolve or
// connection once over it; a correct password hands its attempt back.
func TestAddAccountLimit(t *testing.T) {
	l := newLimitedService(t, limits(3, 3))
	l.conn.err = errRejected
	for i := range 3 {
		var invalid *ErrInvalidAccount
		if err := l.add("user-1", "victim@example.com"); !errors.As(err, &invalid) {
			t.Fatalf("attempt %d: error = %v, want *ErrInvalidAccount", i+1, err)
		}
		l.clock.advance(time.Minute)
	}
	before := l.work()
	wantTooMany(t, l.add("user-2", "victim+x@example.com"), 12*time.Minute)
	if after := l.work(); after != before {
		t.Fatalf("work (lookups, resolves, connections) went from %v to %v on a refused attempt", before, after)
	}
	// user-1 is over the limit for any mailbox.
	wantTooMany(t, l.add("user-1", "other@example.com"), 12*time.Minute)

	// A correct password costs another person nothing.
	l.conn.err = nil
	for i := range 4 {
		if err := l.add("user-3", "own@example.com"); err != nil && !errors.Is(err, ErrAccountExists) {
			t.Fatalf("correct password %d: %v", i+1, err)
		}
	}
}
