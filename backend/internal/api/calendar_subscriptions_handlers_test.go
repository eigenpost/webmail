package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
)

// fakeSubscriptions keeps subscriptions in memory, as the Postgres store does.
type fakeSubscriptions struct {
	mu     sync.Mutex
	next   int
	subs   []calendar.Subscription
	owners map[string]string
}

func (f *fakeSubscriptions) Subscriptions(_ context.Context, userID string) ([]calendar.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []calendar.Subscription
	for _, s := range f.subs {
		if f.owners[s.ID] == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeSubscriptions) Subscription(_ context.Context, userID, id string) (calendar.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.subs {
		if s.ID == id && f.owners[id] == userID {
			return s, nil
		}
	}
	return calendar.Subscription{}, calendar.ErrNotFound
}

func (f *fakeSubscriptions) AddSubscription(_ context.Context, userID string, sub calendar.Subscription) (calendar.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	sub.ID = fmt.Sprintf("00000000-0000-4000-9000-%012d", f.next)
	f.subs = append(f.subs, sub)
	f.owners[sub.ID] = userID
	return sub, nil
}

func (f *fakeSubscriptions) UpdateSubscription(_ context.Context, userID, id string, name, color *string, colorSet bool) (calendar.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.subs {
		if s.ID == id && f.owners[id] == userID {
			if name != nil {
				s.Name = *name
			}
			if colorSet {
				s.Color = color
			}
			f.subs[i] = s
			return s, nil
		}
	}
	return calendar.Subscription{}, calendar.ErrNotFound
}

func (f *fakeSubscriptions) DeleteSubscription(_ context.Context, userID, id string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.subs {
		if s.ID == id && f.owners[id] == userID {
			f.subs = append(f.subs[:i], f.subs[i+1:]...)
			for _, other := range f.subs {
				if other.URL == s.URL {
					return s.URL, true, nil
				}
			}
			return s.URL, false, nil
		}
	}
	return "", false, calendar.ErrNotFound
}

const testFeed = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Holidays//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:new-year@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;VALUE=DATE:20270101\r\nDTEND;VALUE=DATE:20270102\r\nSUMMARY:New Year\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// subscriptionServer serves the subscription routes; the feed server is the only address
// its feeds may dial, as the guarded dialer allows only public ones.
func subscriptionServer(t *testing.T) (*httptest.Server, http.Handler) {
	t.Helper()
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/h.ics":
			fmt.Fprint(w, testFeed)
		case "/page":
			fmt.Fprint(w, "<html></html>")
		case "/inside":
			http.Redirect(w, r, "http://192.168.1.1/h.ics", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feed.Close)
	allowed := strings.TrimPrefix(feed.URL, "http://")
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != allowed {
			return nil, fmt.Errorf("blocked address %s", address)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	store := &fakeSubscriptions{owners: map[string]string{}}
	return feed, NewCalendarSubscriptionHandlers(CalendarSubscriptions{Store: store, Feeds: calendar.NewFeeds(dial)})
}

func TestCalendarSubscriptionLifecycle(t *testing.T) {
	t.Parallel()
	feed, h := subscriptionServer(t)
	link := strings.Replace(feed.URL, "http://", "webcal://", 1) + "/h.ics"
	// webcal is https, which the feed server doesn't speak; plain http is kept as it is.
	code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-subscriptions", map[string]any{"url": link, "name": "Holidays", "color": "red"})
	if code != http.StatusUnprocessableEntity || out["error"] != "feed_unreachable" {
		t.Errorf("webcal POST: %d %v", code, out)
	}
	code, sub := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-subscriptions", map[string]any{"url": feed.URL + "/h.ics", "name": " Holidays ", "color": "Red"})
	if code != http.StatusCreated || sub["name"] != "Holidays" || sub["color"] != "red" || sub["stale"] != false || sub["fetchedAt"] == nil {
		t.Fatalf("POST: %d %v", code, sub)
	}
	id := sub["id"].(string)
	if code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-subscriptions", map[string]any{"url": feed.URL + "/h.ics", "name": "Again"}); code != http.StatusConflict || out["error"] != "subscription_exists" {
		t.Errorf("second POST: %d %v", code, out)
	}

	code, out = linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-subscriptions/"+id+"/events?from=2026-12-15T00:00:00Z&to=2027-01-15T00:00:00Z", nil)
	if code != http.StatusOK || out["stale"] != false {
		t.Fatalf("events: %d %v", code, out)
	}
	events := out["events"].([]any)
	if len(events) != 1 || events[0].(map[string]any)["title"] != "New Year" || events[0].(map[string]any)["calendarId"] != id {
		t.Errorf("events = %v", events)
	}
	if code, _ := linkCall(t, h, "u2", http.MethodGet, "/api/v1/calendar-subscriptions/"+id+"/events?from=2026-12-15T00:00:00Z&to=2027-01-15T00:00:00Z", nil); code != http.StatusNotFound {
		t.Errorf("another user's events: %d", code)
	}

	if code, out := linkCall(t, h, "u1", http.MethodPatch, "/api/v1/calendar-subscriptions/"+id, map[string]any{"color": nil}); code != http.StatusOK || out["color"] != nil || out["name"] != "Holidays" {
		t.Errorf("PATCH: %d %v", code, out)
	}
	if code, out := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-subscriptions", nil); code != http.StatusOK || len(out["subscriptions"].([]any)) != 1 {
		t.Errorf("GET: %d %v", code, out)
	}
	if code, _ := linkCall(t, h, "u1", http.MethodDelete, "/api/v1/calendar-subscriptions/"+id, nil); code != http.StatusNoContent {
		t.Errorf("DELETE: %d", code)
	}
}

func TestCalendarSubscriptionRefused(t *testing.T) {
	t.Parallel()
	feed, h := subscriptionServer(t)
	for _, tc := range []struct {
		body  map[string]any
		code  int
		error string
	}{
		{map[string]any{"url": "ftp://example.org/h.ics", "name": "X"}, 400, "invalid_request"},
		{map[string]any{"url": feed.URL + "/h.ics", "name": ""}, 400, "invalid_request"},
		{map[string]any{"url": feed.URL + "/h.ics", "name": "X", "color": "mauve"}, 400, "invalid_request"},
		{map[string]any{"url": feed.URL + "/page", "name": "X"}, 422, "not_a_calendar"},
		{map[string]any{"url": feed.URL + "/inside", "name": "X"}, 422, "feed_unreachable"},
		{map[string]any{"url": "http://127.0.0.1:1/h.ics", "name": "X"}, 422, "feed_unreachable"},
	} {
		code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-subscriptions", tc.body)
		if code != tc.code || out["error"] != tc.error {
			t.Errorf("%v: %d %v", tc.body, code, out)
		}
	}
}
