package auth

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// sessionsFixture signs alice in twice and bob once, each with the client
// signInContext carries.
type sessionsFixture struct {
	svc   *service
	fs    *fakeStore
	clock time.Time
	// alice's two sessions and bob's one.
	aliceOld, aliceNew, bob Session
}

func newSessionsFixture(t *testing.T) *sessionsFixture {
	t.Helper()
	svc, fs := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	f := &sessionsFixture{svc: svc, fs: fs, clock: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)}
	svc.now = func() time.Time { return f.clock }
	login := func(email string) Session {
		t.Helper()
		res, err := svc.Login(signInContext(), LoginRequest{Email: email, Password: "hunter2"})
		if err != nil {
			t.Fatal(err)
		}
		return res.Session
	}
	f.aliceOld = login("alice@example.com")
	// The test service's sessions last an hour.
	f.clock = f.clock.Add(10 * time.Minute)
	f.aliceNew = login("alice@example.com")
	f.bob = login("bob@example.com")
	return f
}

// A session is listed with an id that isn't its token, the client it
// signed in from, the current one first and then the most recently active.
func TestSessions_List(t *testing.T) {
	f := newSessionsFixture(t)
	userID := f.aliceOld.UserID
	if f.aliceNew.UserID != userID || f.bob.UserID == userID {
		t.Fatal("unexpected users")
	}

	list, err := f.svc.ListSessions(context.Background(), userID, f.aliceOld.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != f.aliceOld.ID || !list[0].Current || list[1].ID != f.aliceNew.ID || list[1].Current {
		t.Fatalf("list = %+v", list)
	}
	for _, ls := range list {
		if ls.ID == "" || ls.ID == f.aliceOld.Token || ls.ID == HashSessionToken(f.aliceOld.Token) || ls.ID == f.aliceNew.Token {
			t.Errorf("id %q", ls.ID)
		}
		if ls.LastAddress != "192.0.2.7" || ls.UserAgent == "" || ls.LastActiveAt.IsZero() || ls.CreatedAt.IsZero() {
			t.Errorf("session = %+v", ls)
		}
	}

	// Without a current session, the newest activity comes first.
	list, err = f.svc.ListSessions(context.Background(), userID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != f.aliceNew.ID || list[0].Current || list[1].Current {
		t.Fatalf("list without a current session = %+v", list)
	}

	// An expired session isn't signed in.
	f.clock = f.aliceOld.ExpiresAt
	list, err = f.svc.ListSessions(context.Background(), userID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != f.aliceNew.ID {
		t.Fatalf("list after the first expired = %+v", list)
	}
}

// Ending a session by id signs it out at its next request; the session in
// use and another person's are refused.
func TestSessions_End(t *testing.T) {
	f := newSessionsFixture(t)
	ctx := context.Background()
	userID := f.aliceOld.UserID

	if err := f.svc.EndSession(ctx, userID, f.aliceNew.ID, f.aliceNew.Token); !errors.Is(err, ErrCurrentSession) {
		t.Errorf("ending the session in use: %v", err)
	}
	if err := f.svc.EndSession(ctx, userID, f.bob.ID, f.aliceNew.Token); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("ending another person's: %v", err)
	}
	if err := f.svc.EndSession(ctx, userID, "nope", f.aliceNew.Token); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("ending an unknown id: %v", err)
	}
	if _, err := f.svc.CurrentUser(ctx, f.bob.Token); err != nil {
		t.Errorf("bob was signed out: %v", err)
	}

	if err := f.svc.EndSession(ctx, userID, f.aliceOld.ID, f.aliceNew.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CurrentUser(ctx, f.aliceOld.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the ended session's next request: %v", err)
	}
	if _, err := f.svc.CurrentUser(ctx, f.aliceNew.Token); err != nil {
		t.Errorf("the session in use was signed out: %v", err)
	}
	if err := f.svc.EndSession(ctx, userID, f.aliceOld.ID, f.aliceNew.Token); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("ending it again: %v", err)
	}
}

// A session's activity reaches the store at most once a minute, with the
// address the request came from; each session counts on its own.
func TestSessions_TouchThrottled(t *testing.T) {
	f := newSessionsFixture(t)
	from := func(addr string) context.Context {
		return WithSignInClient(context.Background(), SignInClient{Address: netip.MustParseAddr(addr)})
	}
	start := f.clock
	lastActive := func(s Session) Session {
		t.Helper()
		got, err := f.fs.GetSession(context.Background(), s.Token)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	writes := func() int {
		f.fs.mu.Lock()
		defer f.fs.mu.Unlock()
		return f.fs.touches
	}

	f.clock = start.Add(2 * time.Minute)
	f.svc.TouchSession(from("198.51.100.4"), f.aliceNew.UserID, f.aliceNew.Token)
	if got := lastActive(f.aliceNew); !got.LastActiveAt.Equal(f.clock) || got.LastAddress != "198.51.100.4" || writes() != 1 {
		t.Fatalf("after the first request: %+v, %d writes", got, writes())
	}

	f.clock = start.Add(2*time.Minute + 59*time.Second)
	f.svc.TouchSession(from("198.51.100.5"), f.aliceNew.UserID, f.aliceNew.Token)
	if got := lastActive(f.aliceNew); !got.LastActiveAt.Equal(start.Add(2*time.Minute)) || got.LastAddress != "198.51.100.4" || writes() != 1 {
		t.Fatalf("within the minute: %+v, %d writes", got, writes())
	}

	// Another session isn't held back by this one.
	f.svc.TouchSession(from("203.0.113.9"), f.bob.UserID, f.bob.Token)
	if got := lastActive(f.bob); got.LastAddress != "203.0.113.9" || writes() != 2 {
		t.Fatalf("bob: %+v, %d writes", got, writes())
	}

	f.clock = start.Add(3 * time.Minute)
	f.svc.TouchSession(from("198.51.100.5"), f.aliceNew.UserID, f.aliceNew.Token)
	if got := lastActive(f.aliceNew); !got.LastActiveAt.Equal(f.clock) || got.LastAddress != "198.51.100.5" || writes() != 3 {
		t.Fatalf("a minute later: %+v, %d writes", got, writes())
	}

	// A cookie naming someone else's session changes nothing of theirs.
	f.clock = start.Add(10 * time.Minute)
	f.svc.TouchSession(from("192.0.2.66"), f.aliceNew.UserID, f.bob.Token)
	if got := lastActive(f.bob); got.LastAddress != "203.0.113.9" {
		t.Errorf("bob's session moved: %+v", got)
	}

	// The memory of writes keeps only the last minute's sessions.
	f.clock = start.Add(20 * time.Minute)
	f.svc.TouchSession(from("198.51.100.5"), f.aliceNew.UserID, f.aliceNew.Token)
	f.svc.activity.mu.Lock()
	kept := len(f.svc.activity.written)
	f.svc.activity.mu.Unlock()
	if kept != 1 {
		t.Errorf("%d sessions remembered", kept)
	}
}

// The session check itself is a request of the session.
func TestSessions_CurrentUserTouches(t *testing.T) {
	f := newSessionsFixture(t)
	f.clock = f.clock.Add(5 * time.Minute)
	ctx := WithSignInClient(context.Background(), SignInClient{Address: netip.MustParseAddr("198.51.100.4")})
	if _, err := f.svc.CurrentUser(ctx, f.aliceNew.Token); err != nil {
		t.Fatal(err)
	}
	got, err := f.fs.GetSession(context.Background(), f.aliceNew.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !got.LastActiveAt.Equal(f.clock) || got.LastAddress != "198.51.100.4" {
		t.Errorf("session = %+v", got)
	}
}
