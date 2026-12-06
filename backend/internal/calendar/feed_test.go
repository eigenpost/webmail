package calendar_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/calendar"
)

const holidays = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Holidays//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:new-year@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;VALUE=DATE:20270101\r\nDTEND;VALUE=DATE:20270102\r\nSUMMARY:New Year\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:weekly@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20261207T090000Z\r\nDTEND:20261207T093000Z\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nSUMMARY:Stand-up\r\nEND:VEVENT\r\n" +
	"BEGIN:VTODO\r\nUID:task@example.org\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:A task\r\nEND:VTODO\r\n" +
	"END:VCALENDAR\r\n"

// feedServer serves body at /h.ics and counts the requests.
type feedServer struct {
	*httptest.Server
	mu       sync.Mutex
	body     string
	status   int
	requests int
}

func newFeedServer(t *testing.T, handler http.HandlerFunc) *feedServer {
	t.Helper()
	f := &feedServer{body: holidays, status: http.StatusOK}
	if handler == nil {
		handler = func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.requests++
			status, body := f.status, f.body
			f.mu.Unlock()
			w.Header().Set("Content-Type", "text/calendar")
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	f.Server = httptest.NewServer(handler)
	t.Cleanup(f.Close)
	return f
}

func (f *feedServer) set(status int, body string) {
	f.mu.Lock()
	f.status, f.body = status, body
	f.mu.Unlock()
}

func (f *feedServer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

// guarded dials only the test servers' addresses, as the guarded dialer dials only public
// ones, and records what else was asked.
type guarded struct {
	mu      sync.Mutex
	allowed map[string]bool
	refused []string
}

func newGuarded(servers ...*httptest.Server) *guarded {
	g := &guarded{allowed: map[string]bool{}}
	for _, s := range servers {
		g.allowed[strings.TrimPrefix(s.URL, "http://")] = true
	}
	return g
}

func (g *guarded) dial(ctx context.Context, network, address string) (net.Conn, error) {
	g.mu.Lock()
	ok := g.allowed[address]
	if !ok {
		g.refused = append(g.refused, address)
	}
	g.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("blocked address %s", address)
	}
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

// clock is a settable time.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestNormalizeFeedURL(t *testing.T) {
	for in, want := range map[string]string{
		"webcal://example.org/h.ics":                             "https://example.org/h.ics",
		"webcals://example.org/h.ics":                            "https://example.org/h.ics",
		"http://example.org/h.ics":                               "http://example.org/h.ics",
		"https://example.org/h.ics":                              "https://example.org/h.ics",
		"ftp://example.org/h.ics":                                "",
		"example.org/h.ics":                                      "",
		"https://" + strings.Repeat("a", 2048) + ".example.org/": "",
	} {
		got, err := calendar.NormalizeFeedURL(in)
		if want == "" && !errors.Is(err, calendar.ErrInvalidFeedURL) || want != "" && (err != nil || got != want) {
			t.Errorf("NormalizeFeedURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// A feed's events are read and repeats expanded; tasks are left out.
func TestFeedEvents(t *testing.T) {
	srv := newFeedServer(t, nil)
	feeds := calendar.NewFeeds(newGuarded(srv.Server).dial)
	feed, err := feeds.Get(context.Background(), srv.URL+"/h.ics")
	if err != nil {
		t.Fatal(err)
	}
	events := feed.Events("sub1", feedTime("2026-12-01T00:00:00Z"), feedTime("2027-01-31T00:00:00Z"))
	var got []string
	for _, e := range events {
		got = append(got, e.Start+" "+e.Title)
		if e.CalendarID != "sub1" || e.ETag != "" {
			t.Errorf("event %+v", e)
		}
	}
	want := []string{"2026-12-07T09:00:00Z Stand-up", "2026-12-14T09:00:00Z Stand-up", "2026-12-21T09:00:00Z Stand-up", "2027-01-01 New Year"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("events = %v, want %v", got, want)
	}
}

func feedTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// A redirect is dialled through the guard again, so it can't lead to a private address.
func TestFeedRedirectToPrivate(t *testing.T) {
	srv := newFeedServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.1/h.ics", http.StatusFound)
	})
	g := newGuarded(srv.Server)
	feeds := calendar.NewFeeds(g.dial)
	if _, err := feeds.Get(context.Background(), srv.URL+"/h.ics"); !errors.Is(err, calendar.ErrFeedUnreachable) {
		t.Fatalf("Get = %v, want ErrFeedUnreachable", err)
	}
	if len(g.refused) != 1 || g.refused[0] != "10.0.0.1:80" {
		t.Errorf("refused %v", g.refused)
	}
}

// At most ten redirects are followed.
func TestFeedRedirects(t *testing.T) {
	var srv *feedServer
	srv = newFeedServer(t, func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/hop/%d", &n); err != nil {
			http.NotFound(w, r)
			return
		}
		if n == 0 {
			fmt.Fprint(w, holidays)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop/%d", n-1), http.StatusFound)
	})
	feeds := calendar.NewFeeds(newGuarded(srv.Server).dial)
	if _, err := feeds.Get(context.Background(), srv.URL+"/hop/10"); err != nil {
		t.Errorf("ten redirects: %v", err)
	}
	if _, err := feeds.Get(context.Background(), srv.URL+"/hop/11"); !errors.Is(err, calendar.ErrFeedUnreachable) {
		t.Errorf("eleven redirects: %v, want ErrFeedUnreachable", err)
	}
}

func TestFeedLimits(t *testing.T) {
	srv := newFeedServer(t, nil)
	feeds := calendar.NewFeeds(newGuarded(srv.Server).dial)
	big := holidays[:len(holidays)-len("END:VCALENDAR\r\n")] + "X-PAD:" + strings.Repeat("a", calendar.MaxFeedBytes) + "\r\nEND:VCALENDAR\r\n"
	srv.set(http.StatusOK, big)
	if _, err := feeds.Get(context.Background(), srv.URL+"/big.ics"); !errors.Is(err, calendar.ErrFeedUnreachable) {
		t.Errorf("over 5 MB: %v, want ErrFeedUnreachable", err)
	}
	srv.set(http.StatusOK, "<html><body>Not here</body></html>")
	if _, err := feeds.Get(context.Background(), srv.URL+"/page.ics"); !errors.Is(err, calendar.ErrNotACalendar) {
		t.Errorf("a web page: %v, want ErrNotACalendar", err)
	}
	srv.set(http.StatusNotFound, "")
	if _, err := feeds.Get(context.Background(), srv.URL+"/gone.ics"); !errors.Is(err, calendar.ErrFeedUnreachable) {
		t.Errorf("404: %v, want ErrFeedUnreachable", err)
	}
}

// A link is fetched at most once an hour; a failed refresh keeps the last copy for a day,
// marked stale.
func TestFeedStaleCopy(t *testing.T) {
	srv := newFeedServer(t, nil)
	c := &clock{t: feedTime("2026-12-06T10:00:00Z")}
	feeds := calendar.NewFeeds(newGuarded(srv.Server).dial, calendar.WithFeedClock(c.now))
	link := srv.URL + "/h.ics"
	ctx := context.Background()
	if _, err := feeds.Get(ctx, link); err != nil {
		t.Fatal(err)
	}
	c.add(59 * time.Minute)
	if feed, err := feeds.Get(ctx, link); err != nil || feed.Stale {
		t.Fatalf("within the hour: %+v, %v", feed, err)
	}
	if n := srv.count(); n != 1 {
		t.Errorf("fetched %d times within the hour, want 1", n)
	}

	srv.set(http.StatusInternalServerError, "")
	c.add(2 * time.Minute)
	feed, err := feeds.Get(ctx, link)
	if err != nil || !feed.Stale || len(feed.Events("s", feedTime("2026-12-01T00:00:00Z"), feedTime("2026-12-31T00:00:00Z"))) != 3 {
		t.Fatalf("after a failed refresh: %+v, %v", feed, err)
	}
	if fetchedAt, stale, ok := feeds.Status(link); !ok || !stale || !fetchedAt.Equal(feedTime("2026-12-06T10:00:00Z")) {
		t.Errorf("Status = %v %v %v", fetchedAt, stale, ok)
	}
	// The failure is remembered: no new fetch within the hour.
	c.add(10 * time.Minute)
	if _, err := feeds.Get(ctx, link); err != nil {
		t.Fatal(err)
	}
	if n := srv.count(); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}

	c.add(24 * time.Hour)
	if _, err := feeds.Get(ctx, link); !errors.Is(err, calendar.ErrFeedUnreachable) {
		t.Errorf("a day later: %v, want ErrFeedUnreachable", err)
	}
	srv.set(http.StatusOK, holidays)
	c.add(2 * time.Minute)
	if feed, err := feeds.Get(ctx, link); err != nil || feed.Stale {
		t.Errorf("once the link answers again: %+v, %v", feed, err)
	}
}
