package calendar

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"
)

// Limits on fetching a calendar link.
const (
	// MaxFeedBytes is the largest feed read.
	MaxFeedBytes = 5 << 20
	// MaxFeedURL is the longest link kept, in characters.
	MaxFeedURL = 2048
	// feedTimeout bounds one fetch, redirects included.
	feedTimeout = 10 * time.Second
	// maxFeedRedirects is how many redirects a fetch follows.
	maxFeedRedirects = 10
	// feedFresh is how long a copy is served without asking the link again: no link is
	// fetched more than once an hour for the whole install.
	feedFresh = time.Hour
	// feedStale is how long after its last good fetch a copy is still served when refreshing
	// it fails.
	feedStale = 24 * time.Hour
	// feedRetry is how soon a link without any copy is asked again after failing, so a
	// person who fixes a link isn't kept waiting an hour, while a dead one isn't hammered.
	feedRetry = time.Minute
)

var (
	// ErrInvalidFeedURL reports a link that isn't http, https, webcal or webcals, or is too long.
	ErrInvalidFeedURL = errors.New("calendar: not a calendar link")
	// ErrFeedUnreachable reports a link that couldn't be fetched: no answer, an error status,
	// too large, too many redirects, or an address that isn't allowed.
	ErrFeedUnreachable = errors.New("calendar: the calendar link couldn't be fetched")
	// ErrNotACalendar reports a link, or a file, that isn't an iCalendar calendar.
	ErrNotACalendar = errors.New("calendar: not a calendar")
)

// NormalizeFeedURL reads a calendar link as it is kept and fetched: webcal and webcals
// become https; http and https stay.
func NormalizeFeedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || utf8.RuneCountInString(raw) > MaxFeedURL {
		return "", ErrInvalidFeedURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", ErrInvalidFeedURL
	}
	switch strings.ToLower(u.Scheme) {
	case "webcal", "webcals", "https":
		u.Scheme = "https"
	case "http":
		u.Scheme = "http"
	default:
		return "", ErrInvalidFeedURL
	}
	u.Fragment = ""
	out := u.String()
	if utf8.RuneCountInString(out) > MaxFeedURL {
		return "", ErrInvalidFeedURL
	}
	return out, nil
}

// Feeds fetches calendar links and keeps the last copy of each in memory, one for the whole
// install however many people subscribe to it. Nothing is written to disk; a restart
// fetches again. It is safe for concurrent use.
type Feeds struct {
	client *http.Client
	now    func() time.Time
	log    *slog.Logger

	mu      sync.Mutex
	entries map[string]*feedEntry
}

// feedEntry is one link's copy and how its last fetch went.
type feedEntry struct {
	// mu is held during a fetch, so a link is fetched once however many ask at the same time.
	mu        sync.Mutex
	objects   []*series
	has       bool
	fetchedAt time.Time
	triedAt   time.Time
	err       error
}

// FeedOption configures Feeds.
type FeedOption func(*Feeds)

// WithFeedClock sets the clock that ages the copies.
func WithFeedClock(now func() time.Time) FeedOption { return func(f *Feeds) { f.now = now } }

// WithFeedLogger sets where feeds that can't be read are logged.
func WithFeedLogger(l *slog.Logger) FeedOption { return func(f *Feeds) { f.log = l } }

// NewFeeds fetches links through dial, which must refuse private, loopback and link-local
// addresses: it is asked again for every redirect, so none can lead inside the network.
func NewFeeds(dial DialFunc, opts ...FeedOption) *Feeds {
	transport := &http.Transport{
		// No proxy from the environment: it would carry connections past the dial policy.
		Proxy:                 nil,
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   feedTimeout,
		ResponseHeaderTimeout: feedTimeout,
	}
	f := &Feeds{
		client:  &http.Client{Transport: transport, Timeout: feedTimeout, CheckRedirect: checkFeedRedirect},
		now:     time.Now,
		log:     slog.Default(),
		entries: map[string]*feedEntry{},
	}
	for _, o := range opts {
		o(f)
	}
	return f
}

// checkFeedRedirect follows at most maxFeedRedirects redirects, each to http or https.
func checkFeedRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxFeedRedirects {
		return fmt.Errorf("%w: more than %d redirects", ErrFeedUnreachable, maxFeedRedirects)
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("%w: a redirect to %s", ErrFeedUnreachable, req.URL.Scheme)
	}
	return nil
}

// Feed is a link's copy as one read sees it.
type Feed struct {
	objects []*series
	log     *slog.Logger
	// FetchedAt is when the copy was fetched.
	FetchedAt time.Time
	// Stale reports a copy kept after refreshing it failed.
	Stale bool
}

// Status is the link's copy without fetching: when it was fetched and whether it's stale.
// ok is false when there is none.
func (f *Feeds) Status(link string) (fetchedAt time.Time, stale bool, ok bool) {
	f.mu.Lock()
	e := f.entries[link]
	f.mu.Unlock()
	if e == nil || !e.mu.TryLock() {
		// A fetch is under way: what it finds is answered next time.
		return time.Time{}, false, false
	}
	defer e.mu.Unlock()
	now := f.now()
	if !e.has || now.Sub(e.fetchedAt) >= feedStale {
		return time.Time{}, false, false
	}
	return e.fetchedAt, e.err != nil && now.Sub(e.fetchedAt) >= feedFresh, true
}

// Drop forgets the link's copy, once no subscription names it.
func (f *Feeds) Drop(link string) {
	f.mu.Lock()
	delete(f.entries, link)
	f.mu.Unlock()
}

// entry is the link's entry, made when there's none. Entries no one has fetched for a day
// are dropped on the way.
func (f *Feeds) entry(link string) *feedEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	for key, e := range f.entries {
		if key == link || !e.mu.TryLock() {
			continue
		}
		if now.Sub(e.triedAt) >= feedStale {
			delete(f.entries, key)
		}
		e.mu.Unlock()
	}
	e := f.entries[link]
	if e == nil {
		e = &feedEntry{}
		f.entries[link] = e
	}
	return e
}

// Get returns the link's copy, fetching it when there's none or it's over an hour old.
// When the fetch fails, a copy from the last day is answered marked stale; without one,
// the error: ErrFeedUnreachable or ErrNotACalendar.
func (f *Feeds) Get(ctx context.Context, link string) (Feed, error) {
	e := f.entry(link)
	e.mu.Lock()
	defer e.mu.Unlock()
	now := f.now()
	if e.has && now.Sub(e.fetchedAt) < feedFresh {
		return Feed{objects: e.objects, log: f.log, FetchedAt: e.fetchedAt}, nil
	}
	wait := feedRetry
	if e.has {
		wait = feedFresh
	}
	if e.triedAt.IsZero() || now.Sub(e.triedAt) >= wait {
		e.triedAt = now
		objects, err := f.fetch(ctx, link)
		if err == nil {
			e.objects, e.has, e.fetchedAt, e.err = objects, true, now, nil
			return Feed{objects: objects, log: f.log, FetchedAt: now}, nil
		}
		f.log.InfoContext(ctx, "calendar: a calendar link couldn't be fetched", "error", err)
		e.err = err
	}
	if e.has && now.Sub(e.fetchedAt) < feedStale {
		return Feed{objects: e.objects, log: f.log, FetchedAt: e.fetchedAt, Stale: true}, nil
	}
	e.objects, e.has = nil, false
	if e.err == nil {
		return Feed{}, ErrFeedUnreachable
	}
	return Feed{}, e.err
}

// fetch reads the link and splits it into its events.
func (f *Feeds) fetch(ctx context.Context, link string) ([]*series, error) {
	ctx, cancel := context.WithTimeout(ctx, feedTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFeedUnreachable, err)
	}
	req.Header.Set("Accept", "text/calendar, */*;q=0.5")
	req.Header.Set("User-Agent", "Eigenpost-Calendar")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFeedUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: the link answered %d", ErrFeedUnreachable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFeedUnreachable, err)
	}
	if len(body) > MaxFeedBytes {
		return nil, fmt.Errorf("%w: over %d bytes", ErrFeedUnreachable, MaxFeedBytes)
	}
	cal, err := ParseFile(body)
	if err != nil {
		return nil, err
	}
	objects, loose := splitObjects(cal)
	var out []*series
	skipped := len(loose)
	for _, o := range objects {
		if !o.onlyEvents() {
			// Tasks and journal entries: a calendar shows events only.
			continue
		}
		s, err := readSeries(o.calendar(cal))
		if err != nil {
			skipped++
			continue
		}
		out = append(out, s)
	}
	if skipped > 0 {
		f.log.InfoContext(ctx, "calendar: a calendar link has events that can't be read; they are left out", "skipped", skipped)
	}
	return out, nil
}

// ParseFile reads an iCalendar file: one VCALENDAR. Anything else is ErrNotACalendar.
func ParseFile(body []byte) (*ical.Calendar, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(body)).Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotACalendar, err)
	}
	if cal.Name != ical.CompCalendar {
		return nil, ErrNotACalendar
	}
	return cal, nil
}

// Events are the feed's occurrences overlapping [from, to), sorted by start and then title,
// as events of the calendar with id. They are read-only: no etag.
func (feed Feed) Events(id string, from, to time.Time) []Event {
	type dated struct {
		at    time.Time
		event Event
	}
	var all []dated
	for _, s := range feed.objects {
		occurrences, err := s.expand(from, to)
		if err != nil {
			if feed.log != nil {
				feed.log.Info("calendar: an event of a calendar link can't be read; it is left out", "error", err)
			}
			continue
		}
		eventID := base64.RawURLEncoding.EncodeToString([]byte(text(s.first(), ical.PropUID)))
		for _, o := range occurrences {
			all = append(all, dated{at: o.start.t, event: toEvent(id, eventID, "", s, o, "")})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].at.Equal(all[j].at) {
			return all[i].at.Before(all[j].at)
		}
		return all[i].event.Title < all[j].event.Title
	})
	out := make([]Event, 0, len(all))
	for _, d := range all {
		out = append(out, d.event)
	}
	return out
}
