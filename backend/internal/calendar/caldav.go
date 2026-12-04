package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// DiscoveryTimeout bounds finding an account's calendar server.
const DiscoveryTimeout = 3 * time.Second

// discoveryTTL is how long a found server, or finding none, is remembered.
const discoveryTTL = time.Hour

// requestTimeout bounds each request to a calendar server.
const requestTimeout = 20 * time.Second

// maxResponseBytes caps a response Imapio reads itself (PROPPATCH's).
const maxResponseBytes = 1 << 20

// DialFunc opens a connection, as net.Dialer.DialContext does.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Account is what finding and opening an account's calendars needs.
type Account struct {
	// ID keys what was found for the account.
	ID string
	// URL is the CalDAV address the configuration names for the account, "" for none:
	// then the IMAP host's /.well-known/caldav is tried.
	URL      string
	IMAPHost string
	// Username and Password are the account's IMAP sign-in.
	Username string
	Password string
	// Address is the account's own address: the organiser of the events it invites to,
	// and the attendee whose answer is myStatus.
	Address string
}

// Service finds accounts' calendar servers and opens them. It is safe for concurrent use.
type Service struct {
	http      *http.Client
	log       *slog.Logger
	now       func() time.Time
	wellKnown func(host string) string

	mu    sync.Mutex
	found map[string]place
}

// place is what discovery found for an account: a server and its calendar home, or none.
type place struct {
	// key is what it was found for; a change in the account's settings looks again.
	key      string
	endpoint string
	home     string
	at       time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithLogger sets where skipped events and discovery results are logged.
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// WithClock sets the clock that ages what discovery found.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithWellKnown replaces the well-known address tried on an account's IMAP host, so tests
// can point it at a local server.
func WithWellKnown(f func(host string) string) Option { return func(s *Service) { s.wellKnown = f } }

// NewService returns a Service whose connections dial as dialFor decides for each host: nil
// from it means a plain connection, otherwise the dialer it gives (the guarded one for hosts
// the configuration doesn't name). dialFor may be nil.
func NewService(dialFor func(host string) DialFunc, opts ...Option) *Service {
	plain := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		// No proxy from the environment: it would carry connections past the dial policy.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if dialFor != nil {
				if dial := dialFor(host); dial != nil {
					return dial(ctx, network, address)
				}
			}
			return plain.DialContext(ctx, network, address)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: requestTimeout,
	}
	s := &Service{
		http:  &http.Client{Transport: transport, Timeout: requestTimeout, CheckRedirect: sameServer},
		log:   slog.Default(),
		now:   time.Now,
		found: map[string]place{},
		wellKnown: func(host string) string {
			return (&url.URL{Scheme: "https", Host: urlHost(host), Path: "/.well-known/caldav"}).String()
		},
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// urlHost is host as a URL's host, bracketing an IPv6 address.
func urlHost(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

// sameServer follows a redirect only on the same server, so the password never goes
// anywhere else.
func sameServer(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// Forget drops what discovery found for the account, so the next open looks again.
func (s *Service) Forget(accountID string) {
	s.mu.Lock()
	delete(s.found, accountID)
	s.mu.Unlock()
}

// Open finds the account's calendar server, or recalls it, and returns a client for it.
// ErrNoServer means the account has none; ErrUnavailable that it couldn't be reached.
func (s *Service) Open(ctx context.Context, a Account) (*Client, error) {
	key := a.URL + "\x00" + strings.ToLower(a.IMAPHost) + "\x00" + a.Username
	s.mu.Lock()
	p, ok := s.found[a.ID]
	s.mu.Unlock()
	if !ok || p.key != key || s.now().Sub(p.at) >= discoveryTTL {
		var err error
		if p, err = s.discover(ctx, a, key); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.found[a.ID] = p
		s.mu.Unlock()
	}
	if p.endpoint == "" {
		return nil, ErrNoServer
	}
	dav, hc, err := s.dav(p.endpoint, a)
	if err != nil {
		s.Forget(a.ID)
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	base, err := url.Parse(p.endpoint)
	if err != nil {
		s.Forget(a.ID)
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return &Client{s: s, accountID: a.ID, me: strings.TrimSpace(a.Address), dav: dav, hc: hc, base: base, home: p.home}, nil
}

func (s *Service) dav(endpoint string, a Account) (*caldav.Client, webdav.HTTPClient, error) {
	hc := webdav.HTTPClientWithBasicAuth(statusClient{s.http}, a.Username, a.Password)
	dav, err := caldav.NewClient(hc, endpoint)
	if err != nil {
		return nil, nil, err
	}
	return dav, hc, nil
}

// discover finds the account's server and calendar home within DiscoveryTimeout: the
// configured address, else what the IMAP host's well-known address leads to on the same
// host. Finding none is a result; a server that can't be reached is an error, not kept.
func (s *Service) discover(ctx context.Context, a Account, key string) (place, error) {
	ctx, cancel := context.WithTimeout(ctx, DiscoveryTimeout)
	defer cancel()
	none := place{key: key, at: s.now()}
	endpoint, configured := a.URL, a.URL != ""
	if !configured {
		if strings.TrimSpace(a.IMAPHost) == "" {
			return none, nil
		}
		found, err := s.followWellKnown(ctx, a)
		if err != nil {
			return place{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if found == "" {
			s.log.InfoContext(ctx, "calendar: no calendar server found", "accountID", a.ID)
			return none, nil
		}
		endpoint = found
	}
	dav, _, err := s.dav(endpoint, a)
	if err != nil {
		return place{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	principal, err := dav.FindCurrentUserPrincipal(ctx)
	home := ""
	if err == nil {
		home, err = dav.FindCalendarHomeSet(ctx, principal)
	}
	if err != nil {
		if !configured && notDAV(err) {
			s.log.InfoContext(ctx, "calendar: the well-known address leads to no calendar server", "accountID", a.ID, "error", err)
			return none, nil
		}
		return place{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if home == "" {
		return place{}, fmt.Errorf("%w: no calendar home", ErrUnavailable)
	}
	return place{key: key, endpoint: endpoint, home: withSlash(home), at: s.now()}, nil
}

// principalProps asks for the signed-in user's principal, which any CalDAV server answers.
const principalProps = `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:current-user-principal/></D:prop></D:propfind>`

// followWellKnown asks the IMAP host's well-known address and follows its redirects on the
// same scheme and host. It returns the CalDAV address it leads to, "" for none.
func (s *Service) followWellKnown(ctx context.Context, a Account) (string, error) {
	target := s.wellKnown(a.IMAPHost)
	start, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	noFollow := *s.http
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for hop := 0; hop < 5; hop++ {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(principalProps))
		if err != nil {
			return "", err
		}
		req.Header.Set("Depth", "0")
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		req.SetBasicAuth(a.Username, a.Password)
		resp, err := noFollow.Do(req)
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		switch code := resp.StatusCode; {
		case code == http.StatusMultiStatus, code == http.StatusUnauthorized:
			// A server that wants a different sign-in is still a calendar server; signing
			// in to it fails next, as unavailable.
			return target, nil
		case code >= 300 && code < 400:
			next, err := url.Parse(target)
			if err != nil {
				return "", err
			}
			if next, err = next.Parse(resp.Header.Get("Location")); err != nil || resp.Header.Get("Location") == "" {
				return "", nil
			}
			if next.Scheme != start.Scheme || next.Host != start.Host {
				return "", nil
			}
			target = next.String()
		case code >= 500:
			return "", &statusError{code: code}
		default:
			return "", nil
		}
	}
	return "", nil
}

// statusError is a calendar server's answer other than success.
type statusError struct{ code int }

func (e *statusError) Error() string {
	return fmt.Sprintf("calendar: the server answered %d %s", e.code, http.StatusText(e.code))
}

// statusClient turns every answer but a success into a statusError, whose code callers can
// read: go-webdav's own error type is internal.
type statusClient struct{ c *http.Client }

func (s statusClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, &statusError{code: resp.StatusCode}
	}
	return resp, nil
}

func statusOf(err error) int {
	var se *statusError
	if errors.As(err, &se) {
		return se.code
	}
	return 0
}

// notDAV reports an answer saying the address isn't a calendar server, as opposed to one
// that can't be reached or refused the sign-in.
func notDAV(err error) bool {
	var ne net.Error
	switch code := statusOf(err); {
	case code == http.StatusUnauthorized, code >= 500:
		return false
	case code != 0:
		return true
	case errors.As(err, &ne), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return false
	default:
		// A success that isn't a multistatus, or one that doesn't parse.
		return true
	}
}

func withSlash(p string) string {
	if strings.HasSuffix(p, "/") {
		return p
	}
	return p + "/"
}

// Client is one account's calendars on its server.
type Client struct {
	s         *Service
	accountID string
	me        string
	dav       *caldav.Client
	hc        webdav.HTTPClient
	base      *url.URL
	home      string
}

// fail turns a server error into the package's: missing things are ErrNotFound, a refused
// write ErrReadOnly, anything else ErrUnavailable, which also drops what discovery found.
func (c *Client) fail(err error, write bool) error {
	switch code := statusOf(err); {
	case code == http.StatusNotFound || code == http.StatusGone:
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case write && code == http.StatusForbidden:
		return fmt.Errorf("%w: %v", ErrReadOnly, err)
	}
	c.s.Forget(c.accountID)
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

var colorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// ValidColor reports whether color is #rrggbb, case ignored.
func ValidColor(color string) bool { return colorPattern.MatchString(strings.ToLower(color)) }

// color reads a server's calendar-color, which Apple writes as #rrggbbaa.
func color(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	if len(v) == 9 {
		v = v[:7]
	}
	if !colorPattern.MatchString(v) {
		return DefaultColor
	}
	return v
}

// list reads the account's event calendars, sorted by name.
func (c *Client) list(ctx context.Context) ([]Calendar, error) {
	found, err := c.dav.FindCalendars(ctx, c.home)
	if err != nil {
		return nil, c.fail(err, false)
	}
	out := []Calendar{}
	for _, f := range found {
		if len(f.SupportedComponentSet) > 0 && !hasEvents(f.SupportedComponentSet) {
			continue
		}
		name := strings.TrimSpace(f.Name)
		if name == "" {
			name = DefaultName
		}
		out = append(out, Calendar{ID: encodeID(f.Path), AccountID: c.accountID, Name: name, Color: color(f.Color), ReadOnly: f.ReadOnly, path: withSlash(f.Path)})
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func hasEvents(components []string) bool {
	for _, name := range components {
		if strings.EqualFold(name, ical.CompEvent) {
			return true
		}
	}
	return false
}

// Calendars lists the account's calendars, making one named Calendar first when it has none.
func (c *Client) Calendars(ctx context.Context) ([]Calendar, error) {
	list, err := c.list(ctx)
	if err != nil || len(list) > 0 {
		return list, err
	}
	if _, err := c.CreateCalendar(ctx, DefaultName, DefaultColor); err != nil {
		return nil, err
	}
	return c.list(ctx)
}

// find returns the calendar with id from list.
func find(list []Calendar, id string) (Calendar, error) {
	for _, cal := range list {
		if cal.ID == id {
			return cal, nil
		}
	}
	return Calendar{}, ErrNotFound
}

// CreateCalendar makes a calendar. name and color are checked by the caller.
func (c *Client) CreateCalendar(ctx context.Context, name, colour string) (Calendar, error) {
	p := c.home + newUID() + "/"
	props, err := calendarProps(name, colour)
	if err != nil {
		return Calendar{}, err
	}
	body := `<?xml version="1.0" encoding="utf-8"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/"><D:set>` + props + `</D:set></C:mkcalendar>`
	resp, err := c.send(ctx, "MKCALENDAR", p, body)
	if err != nil {
		return Calendar{}, c.fail(err, true)
	}
	resp.Body.Close()
	return Calendar{ID: encodeID(p), AccountID: c.accountID, Name: name, Color: strings.ToLower(colour), path: p}, nil
}

// UpdateCalendar renames and recolours a calendar.
func (c *Client) UpdateCalendar(ctx context.Context, id, name, colour string) (Calendar, error) {
	list, err := c.list(ctx)
	if err != nil {
		return Calendar{}, err
	}
	cal, err := find(list, id)
	if err != nil {
		return Calendar{}, err
	}
	if cal.ReadOnly {
		return Calendar{}, ErrReadOnly
	}
	props, err := calendarProps(name, colour)
	if err != nil {
		return Calendar{}, err
	}
	body := `<?xml version="1.0" encoding="utf-8"?><D:propertyupdate xmlns:D="DAV:" xmlns:A="http://apple.com/ns/ical/"><D:set>` + props + `</D:set></D:propertyupdate>`
	resp, err := c.send(ctx, "PROPPATCH", cal.path, body)
	if err != nil {
		return Calendar{}, c.fail(err, true)
	}
	defer resp.Body.Close()
	if err := propstatOK(resp.Body); err != nil {
		return Calendar{}, c.fail(err, true)
	}
	cal.Name, cal.Color = name, strings.ToLower(colour)
	return cal, nil
}

// DeleteCalendar removes a calendar and its events. The account's last writable calendar
// stays.
func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	list, err := c.list(ctx)
	if err != nil {
		return err
	}
	cal, err := find(list, id)
	if err != nil {
		return err
	}
	if cal.ReadOnly {
		return ErrReadOnly
	}
	writable := 0
	for _, other := range list {
		if !other.ReadOnly && other.ID != id {
			writable++
		}
	}
	if writable == 0 {
		return ErrLastCalendar
	}
	if err := c.dav.RemoveAll(ctx, cal.path, nil); err != nil {
		return c.fail(err, true)
	}
	return nil
}

func calendarProps(name, colour string) (string, error) {
	var b strings.Builder
	b.WriteString("<D:prop><D:displayname>")
	if err := xml.EscapeText(&b, []byte(name)); err != nil {
		return "", err
	}
	b.WriteString("</D:displayname><A:calendar-color>")
	b.WriteString(strings.ToLower(colour))
	b.WriteString("</A:calendar-color></D:prop>")
	return b.String(), nil
}

// send makes a request Imapio writes itself, for what go-webdav's client lacks.
func (c *Client) send(ctx context.Context, method, p, body string) (*http.Response, error) {
	u := c.base.ResolveReference(&url.URL{Path: p})
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	return c.hc.Do(req)
}

// propstatOK reads a PROPPATCH multistatus and fails on any property the server refused.
func propstatOK(body io.Reader) error {
	var ms struct {
		Responses []struct {
			Status    string `xml:"DAV: status"`
			Propstats []struct {
				Status string `xml:"DAV: status"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(io.LimitReader(body, maxResponseBytes)).Decode(&ms); err != nil {
		return fmt.Errorf("calendar: PROPPATCH answer: %w", err)
	}
	check := func(line string) error {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil
		}
		code, err := strconv.Atoi(fields[1])
		if err != nil || code < 200 || code > 299 {
			return &statusError{code: code}
		}
		return nil
	}
	for _, r := range ms.Responses {
		if err := check(r.Status); err != nil {
			return err
		}
		for _, ps := range r.Propstats {
			if err := check(ps.Status); err != nil {
				return err
			}
		}
	}
	return nil
}

// quote gives an ETag as servers send it: go-webdav hands it over unquoted.
func quote(etag string) string {
	if etag == "" || strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, "W/") {
		return etag
	}
	return `"` + etag + `"`
}

// Events returns the occurrences overlapping [from, to) in the calendars named by ids, or
// all of them when ids is empty, sorted by start and then title.
func (c *Client) Events(ctx context.Context, ids []string, from, to time.Time) ([]Event, error) {
	list, err := c.Calendars(ctx)
	if err != nil {
		return nil, err
	}
	chosen := list
	if len(ids) > 0 {
		chosen = nil
		for _, id := range ids {
			cal, err := find(list, id)
			if err != nil {
				return nil, err
			}
			chosen = append(chosen, cal)
		}
	}
	type dated struct {
		at    time.Time
		event Event
	}
	var all []dated
	for _, cal := range chosen {
		objects, err := c.dav.QueryCalendar(ctx, cal.path, &caldav.CalendarQuery{
			CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true},
			CompFilter: caldav.CompFilter{Name: ical.CompCalendar, Comps: []caldav.CompFilter{{
				Name: ical.CompEvent, Start: from.Add(-allDaySlack), End: to.Add(allDaySlack),
			}}},
		})
		if err != nil {
			return nil, c.fail(err, false)
		}
		for _, object := range objects {
			s, err := readSeries(object.Data)
			var occurrences []occurrence
			if err == nil {
				occurrences, err = s.expand(from, to)
			}
			if err != nil {
				c.s.log.WarnContext(ctx, "calendar: an event can't be read; it is left out", "accountID", c.accountID, "error", err)
				continue
			}
			for _, o := range occurrences {
				all = append(all, dated{at: o.start.t, event: toEvent(cal.ID, encodeID(object.Path), quote(object.ETag), s, o, c.me)})
			}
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
	return out, nil
}

// stored is an event as the server holds it.
type stored struct {
	cal    Calendar
	path   string
	etag   string
	series *series
}

// object reads the event with id and the calendar holding it.
func (c *Client) object(ctx context.Context, list []Calendar, id string) (stored, error) {
	p, ok := decodeID(id)
	if !ok {
		return stored{}, ErrNotFound
	}
	var holder *Calendar
	for i := range list {
		if path.Dir(p) == strings.TrimSuffix(list[i].path, "/") {
			holder = &list[i]
			break
		}
	}
	if holder == nil {
		return stored{}, ErrNotFound
	}
	obj, err := c.dav.GetCalendarObject(ctx, p)
	if err != nil {
		return stored{}, c.fail(err, false)
	}
	s, err := readSeries(obj.Data)
	if err != nil {
		return stored{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return stored{cal: *holder, path: p, etag: quote(obj.ETag), series: s}, nil
}

// changed is the ChangedError for the event at st, read again from the server.
func (c *Client) changed(ctx context.Context, list []Calendar, id string, occ *time.Time) error {
	st, err := c.object(ctx, list, id)
	if err != nil {
		return err
	}
	current, err := eventFor(st.cal.ID, id, st.etag, st.series, occ, c.me)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return &ChangedError{Current: current}
}

// readBack reads a written event again for the answer: the server may have rewritten it.
func (c *Client) readBack(ctx context.Context, cal Calendar, p string, occ *time.Time) (Event, error) {
	obj, err := c.dav.GetCalendarObject(ctx, p)
	if err != nil {
		return Event{}, c.fail(err, false)
	}
	s, err := readSeries(obj.Data)
	if err != nil {
		return Event{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	e, err := eventFor(cal.ID, encodeID(p), quote(obj.ETag), s, occ, c.me)
	if err != nil {
		return Event{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return e, nil
}

// CreateEvent writes a new event and returns its first occurrence. A *FieldError reports a
// draft that fails validation.
func (c *Client) CreateEvent(ctx context.Context, d Draft) (Event, error) {
	checked, err := d.check()
	if err != nil {
		return Event{}, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Event{}, err
	}
	cal, err := find(list, d.CalendarID)
	if err != nil {
		return Event{}, err
	}
	if cal.ReadOnly {
		return Event{}, ErrReadOnly
	}
	uid := newUID()
	obj, err := newObject(uid, checked, c.me, c.s.now())
	if err != nil {
		return Event{}, err
	}
	p := cal.path + uid + ".ics"
	if _, err := c.dav.PutCalendarObject(ctx, p, obj, &caldav.PutCalendarObjectOptions{IfNoneMatch: "*"}); err != nil {
		return Event{}, c.fail(err, true)
	}
	return c.readBack(ctx, cal, p, nil)
}

// Scopes of a change or delete on a repeating event.
const (
	ScopeAll  = "all"
	ScopeThis = "this"
)

// ChangeEvent changes the event with id. With ScopeThis and occ, only that occurrence
// changes (an exception); with ScopeAll the whole event does. A *FieldError reports a draft
// that fails validation, a *ChangedError a newer copy on the server.
func (c *Client) ChangeEvent(ctx context.Context, id string, occ *time.Time, scope string, d Draft) (Event, error) {
	checked, err := d.check()
	if err != nil {
		return Event{}, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Event{}, err
	}
	st, err := c.object(ctx, list, id)
	if err != nil {
		return Event{}, err
	}
	target, err := find(list, d.CalendarID)
	if err != nil {
		return Event{}, err
	}
	moving := target.ID != st.cal.ID
	if moving && scope == ScopeThis {
		return Event{}, &FieldError{Field: "calendarId", Reason: "only the whole event moves to another calendar"}
	}
	if st.cal.ReadOnly || target.ReadOnly {
		return Event{}, ErrReadOnly
	}
	if d.ETag != "" && d.ETag != st.etag {
		return Event{}, c.changed(ctx, list, id, occ)
	}
	now := c.s.now()
	s := st.series
	var answerFor *time.Time
	if scope == ScopeThis && occ != nil && s.repeating() {
		if err := changeThis(s, checked, *occ, c.me, now); err != nil {
			return Event{}, err
		}
		answerFor = occ
	} else {
		var ref *eventTime
		if occ != nil && s.repeating() {
			r, err := s.recurrenceForm(*occ)
			if err != nil {
				return Event{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			if ex := s.exception(*occ); ex != nil {
				if r, _, err = span(ex, s.cal); err != nil {
					return Event{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
				}
			}
			ref = &r
		}
		if err := changeAll(s, checked, ref, c.me, now); err != nil {
			return Event{}, err
		}
	}
	if !moving {
		if _, err := c.dav.PutCalendarObject(ctx, st.path, s.cal, &caldav.PutCalendarObjectOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
			if statusOf(err) == http.StatusPreconditionFailed {
				return Event{}, c.changed(ctx, list, id, occ)
			}
			return Event{}, c.fail(err, true)
		}
		return c.readBack(ctx, st.cal, st.path, answerFor)
	}
	p := target.path + path.Base(st.path)
	if _, err := c.dav.PutCalendarObject(ctx, p, s.cal, &caldav.PutCalendarObjectOptions{IfNoneMatch: "*"}); err != nil {
		return Event{}, c.fail(err, true)
	}
	if err := c.dav.RemoveAll(ctx, st.path, &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
		return Event{}, c.fail(err, true)
	}
	return c.readBack(ctx, target, p, nil)
}

// DeleteEvent removes the event with id, or with ScopeThis and occ only that occurrence.
// etag, when given, is the copy the delete is based on.
func (c *Client) DeleteEvent(ctx context.Context, id string, occ *time.Time, scope, etag string) error {
	list, err := c.list(ctx)
	if err != nil {
		return err
	}
	st, err := c.object(ctx, list, id)
	if err != nil {
		return err
	}
	if st.cal.ReadOnly {
		return ErrReadOnly
	}
	if etag != "" && etag != st.etag {
		return c.changed(ctx, list, id, occ)
	}
	if scope == ScopeThis && occ != nil && st.series.repeating() {
		if err := deleteThis(st.series, *occ, c.s.now()); err != nil {
			return err
		}
		if _, err := c.dav.PutCalendarObject(ctx, st.path, st.series.cal, &caldav.PutCalendarObjectOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
			if statusOf(err) == http.StatusPreconditionFailed {
				return c.changed(ctx, list, id, occ)
			}
			return c.fail(err, true)
		}
		return nil
	}
	if err := c.dav.RemoveAll(ctx, st.path, &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
		if statusOf(err) == http.StatusPreconditionFailed {
			return c.changed(ctx, list, id, occ)
		}
		return c.fail(err, true)
	}
	return nil
}
