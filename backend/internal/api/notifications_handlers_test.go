package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// fakeNotifications hands out one notification stream fed by events.
type fakeNotifications struct {
	mu     sync.Mutex
	events chan live.Event
	closed chan struct{}
	userID string
}

func newFakeNotifications() *fakeNotifications {
	return &fakeNotifications{events: make(chan live.Event, 8), closed: make(chan struct{})}
}

func (f *fakeNotifications) Notifications(ctx context.Context, userID string) (*live.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userID = userID
	return live.NewSubscription(f.events, func() { close(f.closed) }), nil
}

func (f *fakeNotifications) user() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.userID
}

// notificationsBehindToken is the handler behind the access token
// middleware, with heartbeat as its heartbeat, and a token for user-1 that
// lasts for ttl.
func notificationsBehindToken(t *testing.T, events NotificationEvents, heartbeat, ttl time.Duration) (http.Handler, string) {
	t.Helper()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-1", ExpiresAt: time.Now().Add(ttl)})
	if err != nil {
		t.Fatal(err)
	}
	h := NewNotificationsHandler(events).(*notificationsHandler)
	h.heartbeat = heartbeat
	return RequireAccessToken(enc, AccessCheck{})(h), token
}

// openNotifications starts GET /api/v1/notifications/events on a test
// server and returns the response and a reader past ": connected".
func openNotifications(t *testing.T, h http.Handler, token string) (*http.Response, *bufio.Reader) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/notifications/events", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/notifications/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	r := bufio.NewReader(resp.Body)
	if got := readBlock(t, r); got != ": connected\n" {
		t.Fatalf("preamble = %q, want \": connected\"", got)
	}
	return resp, r
}

func TestNotifications_Refused(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeNotifications()
	tests := []struct {
		name string
		h    http.Handler
		want int
		body string
	}{
		{"no token", RequireAccessToken(enc, AccessCheck{})(NewNotificationsHandler(fake)), http.StatusUnauthorized, ""},
		{"no user", NewNotificationsHandler(fake), http.StatusUnauthorized, "unauthenticated"},
		{"live updates off", NewNotificationsHandler(nil), http.StatusNotFound, "unsupported_extension"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/events", nil))
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.body) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body.String(), tt.want, tt.body)
			}
		})
	}
	if fake.user() != "" {
		t.Fatal("a stream was opened for a refused request")
	}
}

func TestNotifications_StreamsEvents(t *testing.T) {
	t.Parallel()
	fake := newFakeNotifications()
	h, token := notificationsBehindToken(t, fake, time.Hour, time.Hour)
	resp, r := openNotifications(t, h, token)

	for k, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no"} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if fake.user() != "user-1" {
		t.Fatalf("stream opened for %q, want the signed-in user-1", fake.user())
	}

	fake.events <- live.Event{Type: live.EventCounts, Data: live.CountsData{Folders: []live.FolderUnseen{{AccountID: "a1", Folder: "INBOX", Unseen: 3}}}}
	want := "event: counts\ndata: {\"folders\":[{\"accountId\":\"a1\",\"folder\":\"INBOX\",\"unseen\":3}]}\n"
	if got := readBlock(t, r); got != want {
		t.Fatalf("counts block = %q, want %q", got, want)
	}

	fake.events <- live.Event{Type: live.EventArrived, Data: live.ArrivedData{Count: 1, Messages: []live.ArrivedMessage{{
		AccountID: "a1", Folder: "INBOX", UID: 9, UIDValidity: 7,
		From: live.Sender{Name: "Bob", Email: "bob@example.net"}, Subject: "Hi",
	}}}}
	want = "event: arrived\ndata: {\"messages\":[{\"accountId\":\"a1\",\"folder\":\"INBOX\",\"uid\":9,\"uidValidity\":7," +
		"\"from\":{\"name\":\"Bob\",\"email\":\"bob@example.net\"},\"subject\":\"Hi\"}],\"count\":1}\n"
	if got := readBlock(t, r); got != want {
		t.Fatalf("arrived block = %q, want %q", got, want)
	}

	fake.events <- live.Event{Type: live.EventServer, Data: live.AccountServerData{AccountID: "a1", Reachable: false}}
	want = "event: server\ndata: {\"accountId\":\"a1\",\"reachable\":false}\n"
	if got := readBlock(t, r); got != want {
		t.Fatalf("server block = %q, want %q", got, want)
	}
}

// TestNotifications_EndsWithOff: notifications turned off end the stream
// after "off", and the subscription is let go.
func TestNotifications_EndsWithOff(t *testing.T) {
	t.Parallel()
	fake := newFakeNotifications()
	h, token := notificationsBehindToken(t, fake, time.Hour, time.Hour)
	_, r := openNotifications(t, h, token)

	fake.events <- live.Event{Type: live.EventOff, Data: live.OffData{}}
	if got := readBlock(t, r); got != "event: off\ndata: {}\n" {
		t.Fatalf("block = %q, want off", got)
	}
	if got := readBlock(t, r); !strings.HasSuffix(got, "<EOF>") {
		t.Fatalf("stream continued after off: %q", got)
	}
	select {
	case <-fake.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the subscription was not closed after off")
	}
}

func TestNotifications_Heartbeat(t *testing.T) {
	t.Parallel()
	h, token := notificationsBehindToken(t, newFakeNotifications(), 20*time.Millisecond, time.Hour)
	_, r := openNotifications(t, h, token)
	if got := readBlock(t, r); got != ": heartbeat\n" {
		t.Fatalf("block = %q, want a heartbeat", got)
	}
}

func TestNotifications_TokenExpiry(t *testing.T) {
	t.Parallel()
	h, token := notificationsBehindToken(t, newFakeNotifications(), time.Hour, 1500*time.Millisecond)
	_, r := openNotifications(t, h, token)
	if got := readBlock(t, r); got != "event: token-expired\ndata: {}\n" {
		t.Fatalf("block at token expiry = %q, want token-expired", got)
	}
	if got := readBlock(t, r); !strings.HasSuffix(got, "<EOF>") {
		t.Fatalf("stream continued after token-expired: %q", got)
	}
}
