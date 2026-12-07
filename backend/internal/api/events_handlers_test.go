package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// fakeLiveEvents hands out one subscription fed by events.
type fakeLiveEvents struct {
	mu          sync.Mutex
	events      chan live.Event
	err         error
	calls       int
	lastEventID string
	closed      chan struct{}
	// unreachable is the account health Reachable reports.
	unreachable bool
}

func newFakeLiveEvents() *fakeLiveEvents {
	return &fakeLiveEvents{events: make(chan live.Event, 8), closed: make(chan struct{})}
}

func (f *fakeLiveEvents) Subscribe(ctx context.Context, userID string, cfg imap.SessionConfig, folder, lastEventID string) (*live.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastEventID = lastEventID
	if f.err != nil {
		return nil, f.err
	}
	return live.NewSubscription(f.events, func() { close(f.closed) }), nil
}

func (f *fakeLiveEvents) Reachable(accountID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.unreachable
}

func staticLiveResolver(ctx context.Context, accountID string) (string, imap.SessionConfig, error) {
	return "user-1", imap.SessionConfig{AccountID: accountID}, nil
}

// openStream starts a request on a test server and returns a line reader.
func openStream(t *testing.T, h http.Handler, header http.Header) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/accounts/{accountID}/events", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/accounts/acct1/events?folder=INBOX", nil)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	return resp, bufio.NewReader(resp.Body), cancel
}

// readBlock reads one SSE block (up to a blank line).
func readBlock(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				done <- b.String() + "<EOF>"
				return
			}
			if line == "\n" {
				done <- b.String()
				return
			}
			b.WriteString(line)
		}
	}()
	select {
	case s := <-done:
		return s
	case <-time.After(3 * time.Second):
		t.Fatal("no SSE block within 3s")
		return ""
	}
}

// readPreamble reads the blocks every stream opens with: ": connected", then
// the account's server state.
func readPreamble(t *testing.T, r *bufio.Reader, reachable bool) {
	t.Helper()
	if got := readBlock(t, r); got != ": connected\n" {
		t.Fatalf("preamble = %q, want \": connected\"", got)
	}
	want := fmt.Sprintf("event: server\ndata: {\"reachable\":%t}\n", reachable)
	if got := readBlock(t, r); got != want {
		t.Fatalf("block after connected = %q, want %q", got, want)
	}
}

func TestEvents_StreamsEvents(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	h := NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour))
	resp, r, _ := openStream(t, h, http.Header{"Last-Event-Id": {"41"}})

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for k, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no"} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	readPreamble(t, r, true)
	if fake.lastEventID != "41" {
		t.Fatalf("Last-Event-ID passed on = %q, want 41", fake.lastEventID)
	}

	fake.events <- live.Event{ID: 42, Type: live.EventNew, Data: live.UIDsData{Folder: "INBOX", UIDs: []uint32{7}, Exists: 3}}
	want := "id: 42\nevent: new\ndata: {\"folder\":\"INBOX\",\"uids\":[7],\"exists\":3}\n"
	if got := readBlock(t, r); got != want {
		t.Fatalf("event block = %q, want %q", got, want)
	}

	fake.events <- live.Event{ID: 43, Type: live.EventRemoved, Data: live.UIDsData{Folder: "INBOX", UIDs: []uint32{7}, Exists: 0}}
	want = "id: 43\nevent: removed\ndata: {\"folder\":\"INBOX\",\"uids\":[7],\"exists\":0}\n"
	if got := readBlock(t, r); got != want {
		t.Fatalf("event block = %q, want %q", got, want)
	}
}

// TestEvents_StreamOpensWhileUnreachable is the
// docs/api/live-and-notifications.md#test-vectors-server-state vector "Stream
// opens while unreachable": the
// server event follows ": connected", without an id.
func TestEvents_StreamOpensWhileUnreachable(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	fake.unreachable = true
	_, r, _ := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)), nil)
	readPreamble(t, r, false)
}

// TestEvents_OneServerEventWhileReachable is the contract vector "Stream
// opens while reachable": exactly one {"reachable": true} after
// ": connected", and no more while the server keeps answering; the next
// block is the next event.
func TestEvents_OneServerEventWhileReachable(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	_, r, _ := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)), nil)
	readPreamble(t, r, true)
	fake.events <- live.Event{ID: 7, Type: live.EventReload, Data: live.ReloadData{Folder: "INBOX", Reason: "r"}}
	if got := readBlock(t, r); !strings.HasPrefix(got, "id: 7\nevent: reload\n") {
		t.Fatalf("block after the server state = %q, want the reload event", got)
	}
}

// TestEvents_ServerEventHasNoID: a server event from the hub is written
// without an id line, so the client's Last-Event-ID is untouched.
func TestEvents_ServerEventHasNoID(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	_, r, _ := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)), nil)
	readPreamble(t, r, true)
	fake.events <- live.Event{Type: live.EventServer, Data: live.ServerData{Reachable: false}}
	fake.events <- live.Event{Type: live.EventServer, Data: live.ServerData{Reachable: true}}
	for _, want := range []string{"event: server\ndata: {\"reachable\":false}\n", "event: server\ndata: {\"reachable\":true}\n"} {
		if got := readBlock(t, r); got != want {
			t.Fatalf("block = %q, want %q", got, want)
		}
	}
}

func TestEvents_Heartbeat(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	_, r, _ := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(20*time.Millisecond)), nil)
	readPreamble(t, r, true)
	if got := readBlock(t, r); got != ": heartbeat\n" {
		t.Fatalf("block = %q, want a heartbeat", got)
	}
}

func TestEvents_EndsWhenClientLeaves(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	_, r, cancel := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)), nil)
	readPreamble(t, r, true)
	cancel()
	select {
	case <-fake.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the subscription was not closed after the client left")
	}
}

func TestEvents_EndsWhenWatchEnds(t *testing.T) {
	t.Parallel()
	fake := newFakeLiveEvents()
	_, r, _ := openStream(t, NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)), nil)
	readPreamble(t, r, true)
	close(fake.events)
	if got := readBlock(t, r); !strings.HasSuffix(got, "<EOF>") {
		t.Fatalf("stream continued after the watch ended: %q", got)
	}
}

func TestEvents_Errors(t *testing.T) {
	t.Parallel()
	get := func(h http.Handler, query string) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		mux.Handle("GET /api/v1/accounts/{accountID}/events", h)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/events"+query, nil))
		return rec
	}

	if rec := get(NewEventsHandler(nil, staticLiveResolver), "?folder=INBOX"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unsupported_extension") {
		t.Errorf("live updates off: %d %s, want 404 unsupported_extension", rec.Code, rec.Body.String())
	}
	if rec := get(NewEventsHandler(newFakeLiveEvents(), staticLiveResolver), ""); rec.Code != http.StatusBadRequest {
		t.Errorf("no folder: %d, want 400", rec.Code)
	}
	gone := newFakeLiveEvents()
	gone.err = imap.ErrFolderGone
	if rec := get(NewEventsHandler(gone, staticLiveResolver), "?folder=Nope"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("unknown folder: %d %s, want 404 not_found", rec.Code, rec.Body.String())
	}
	down := newFakeLiveEvents()
	down.err = &imap.ErrUnavailable{Err: errors.New("mail server not answering")}
	if rec := get(NewEventsHandler(down, staticLiveResolver), "?folder=Work"); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "imap_unavailable") {
		t.Errorf("server not answering: %d %s, want 502 imap_unavailable", rec.Code, rec.Body.String())
	}
	reauth := newFakeLiveEvents()
	reauth.err = &imap.ErrReauthRequired{Err: errors.New("no")}
	if rec := get(NewEventsHandler(reauth, staticLiveResolver), "?folder=INBOX"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "reauth_required") {
		t.Errorf("rejected credentials: %d %s, want 409 reauth_required", rec.Code, rec.Body.String())
	}
}

func TestEvents_TokenExpiry(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-1", ExpiresAt: time.Now().Add(1500 * time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeLiveEvents()
	h := RequireAccessToken(enc, AccessCheck{})(NewEventsHandler(fake, staticLiveResolver, WithHeartbeat(time.Hour)))
	_, r, _ := openStream(t, h, http.Header{"Authorization": {"Bearer " + token}})
	readPreamble(t, r, true)
	if got := readBlock(t, r); got != "event: token-expired\ndata: {}\n" {
		t.Fatalf("block at token expiry = %q, want token-expired", got)
	}
}

// TestEvents_OtherUsersAccount: user B can't open a stream on
// user A's account, and no watch starts.
func TestEvents_OtherUsersAccount(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	owns := func(ctx context.Context, userID, accountID string) (auth.MailAccount, error) {
		if userID == "user-a" && accountID == "acct1" {
			return auth.MailAccount{ID: accountID, OwnerUserID: userID}, nil
		}
		return auth.MailAccount{}, errors.New("not found")
	}
	fake := newFakeLiveEvents()
	h := RequireAccessToken(enc, AccessCheck{})(RequireAccountOwnership(owns)(NewEventsHandler(fake, staticLiveResolver)))

	tokenB, _ := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-b", ExpiresAt: time.Now().Add(time.Hour)})
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/accounts/{accountID}/events", h)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/events?folder=INBOX", nil)
	req.Header.Set("Authorization", "Bearer "+tokenB)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("user B on user A's account: %d, want 404 like every account endpoint", rec.Code)
	}
	if fake.calls != 0 {
		t.Fatal("a watch was started for another user's account")
	}
}
