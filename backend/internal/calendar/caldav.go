package calendar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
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

// maxResponseBytes caps a response Eigenpost reads itself (PROPPATCH's).
const maxResponseBytes = 1 << 20

// DialFunc opens a connection, as net.Dialer.DialContext does.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Account is what finding and opening an account's calendars needs.
type Account struct {
	// ID keys what was found for the account.
	ID string
	// URL is the CalDAV address the configuration names for the account, "" for none:
	// then the IMAP host's /.well-known/caldav is tried.
	URL string
	// PhoneURL is where phones reach the calendars when that isn't where Eigenpost does (a
	// server Eigenpost reaches on a private network); "" means the same address.
	PhoneURL string
	IMAPHost string
	// Username and Password are the account's IMAP sign-in.
	Username string
	Password string
	// Address is the account's own address: the organiser of the events it invites to,
	// and the attendee whose answer is myStatus.
	Address string
	// Bearer, when set, gives the access token sent instead of the password: a Google
	// account's calendars sign in with the token its grant gives.
	Bearer func(ctx context.Context) (string, error)
	// Managed names the provider that keeps the account's calendars ("google"), "" when the
	// person manages them here. Managed calendars can't be made, renamed, recoloured or
	// deleted.
	Managed string
	// NoMail is set for an account with no mail to send invitations from (a linked calendar
	// account): its events' guests stay as the server holds them, and no mail is owed.
	NoMail bool
}

// Service finds accounts' calendar servers and opens them. It is safe for concurrent use.
type Service struct {
	http      *http.Client
	log       *slog.Logger
	now       func() time.Time
	wellKnown func(host string) string
	// forwards reports whether a host is told the visitor's address (WithClientAddressTo).
	forwards func(host string) bool

	// srv looks up a domain's CalDAV SRV and TXT records, for finding a linked server.
	srv Resolver

	mu    sync.Mutex
	found map[string]place
	// importing holds one slot per source while an import into it runs.
	importing map[string]chan struct{}
}

// place is what discovery found for an account: a server and its calendar home, or none.
type place struct {
	// key is what it was found for; a change in the account's settings looks again.
	key       string
	endpoint  string
	principal string
	home      string
	at        time.Time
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
		log:       slog.Default(),
		now:       time.Now,
		found:     map[string]place{},
		importing: map[string]chan struct{}{},
		srv:       net.DefaultResolver,
		wellKnown: func(host string) string {
			return (&url.URL{Scheme: "https", Host: urlHost(host), Path: "/.well-known/caldav"}).String()
		},
	}
	for _, o := range opts {
		o(s)
	}
	s.http = &http.Client{Transport: namedTransport{base: transport, forwards: s.forwards}, Timeout: requestTimeout, CheckRedirect: sameServer}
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
	phone := p.endpoint
	if a.PhoneURL != "" {
		phone = a.PhoneURL
	}
	return &Client{s: s, accountID: a.ID, me: strings.TrimSpace(a.Address), dav: dav, hc: hc, base: base, home: p.home,
		principal: p.principal, managed: a.Managed, noMail: a.NoMail, sync: Sync{URL: phone, Username: a.Username}}, nil
}

func (s *Service) dav(endpoint string, a Account) (*caldav.Client, webdav.HTTPClient, error) {
	var hc webdav.HTTPClient
	if a.Bearer != nil {
		hc = bearerClient{c: statusClient{s.http}, token: a.Bearer}
	} else {
		hc = webdav.HTTPClientWithBasicAuth(statusClient{s.http}, a.Username, a.Password)
	}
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
		return place{}, unavailable(err)
	}
	if home == "" {
		return place{}, fmt.Errorf("%w: no calendar home", ErrUnavailable)
	}
	return place{key: key, endpoint: endpoint, principal: principal, home: withSlash(home), at: s.now()}, nil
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

// unavailable is err as ErrUnavailable, and also as ErrSignInRefused when the server refused
// the sign-in, so a linked account can say its password stopped working.
func unavailable(err error) error {
	if statusOf(err) == http.StatusUnauthorized {
		return fmt.Errorf("%w: %w: %w", ErrUnavailable, ErrSignInRefused, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// bearerClient signs each request with an access token instead of a password.
type bearerClient struct {
	c     webdav.HTTPClient
	token func(ctx context.Context) (string, error)
}

func (b bearerClient) Do(req *http.Request) (*http.Response, error) {
	token, err := b.token(req.Context())
	if err != nil {
		return nil, fmt.Errorf("calendar: no access token: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return b.c.Do(req)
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
	principal string
	home      string
	sync      Sync
	managed   string
	noMail    bool
}

// Managed names who keeps the account's calendars ("google"), "" when Eigenpost manages them.
func (c *Client) Managed() string { return c.managed }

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
	return unavailable(err)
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
		out = append(out, Calendar{ID: encodeID(f.Path), AccountID: c.accountID, Name: name, Color: ColorOf(f.Color), ReadOnly: f.ReadOnly, path: withSlash(f.Path)})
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
	// Calendars kept by a provider are made there, not here.
	if err != nil || len(list) > 0 || c.managed != "" {
		return list, err
	}
	if _, err := c.makeCalendar(ctx, DefaultName, nil); err != nil {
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

// send makes a request Eigenpost writes itself, for what go-webdav's client lacks.
func (c *Client) send(ctx context.Context, method, p, body string) (*http.Response, error) {
	u := c.base.ResolveReference(&url.URL{Path: p})
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	return c.hc.Do(req)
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

// CreateEvent writes a new event and returns its first occurrence, with the invitations
// its guests are owed. A *FieldError reports a draft that fails validation.
func (c *Client) CreateEvent(ctx context.Context, d Draft) (Event, []Notice, error) {
	if c.noMail {
		// No invitation could be sent, so a new event gets no guests.
		d.Attendees = nil
	}
	checked, err := d.check()
	if err != nil {
		return Event{}, nil, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Event{}, nil, err
	}
	cal, err := find(list, d.CalendarID)
	if err != nil {
		return Event{}, nil, err
	}
	if cal.ReadOnly {
		return Event{}, nil, ErrReadOnly
	}
	uid := newUID()
	now := c.s.now()
	obj, err := newObject(uid, checked, c.me, now)
	if err != nil {
		return Event{}, nil, err
	}
	p := cal.path + uid + ".ics"
	if _, err := c.write(ctx, p, obj, &caldav.PutCalendarObjectOptions{IfNoneMatch: "*"}); err != nil {
		return Event{}, nil, c.fail(err, true)
	}
	e, err := c.readBack(ctx, cal, p, nil)
	if err != nil {
		return Event{}, nil, err
	}
	if c.noMail {
		return e, nil, nil
	}
	notices, err := savedNotices(nil, obj, c.me, now)
	return e, c.notices(ctx, notices, err), nil
}

// notices passes on the mail a write owes. The write is done by then, so a notice that
// can't be built is logged rather than failing it.
func (c *Client) notices(ctx context.Context, list []Notice, err error) []Notice {
	if err != nil {
		c.s.log.ErrorContext(ctx, "calendar: the event was saved but its guests' mail can't be written", "accountID", c.accountID, "error", err)
		return nil
	}
	return list
}

// Scopes of a change or delete on a repeating event.
const (
	ScopeAll  = "all"
	ScopeThis = "this"
)

// ChangeEvent changes the event with id. With ScopeThis and occ, only that occurrence
// changes (an exception); with ScopeAll the whole event does. It returns the mail the
// guests are owed. A *FieldError reports a draft that fails validation, a *ChangedError a
// newer copy on the server.
func (c *Client) ChangeEvent(ctx context.Context, id string, occ *time.Time, scope string, d Draft) (Event, []Notice, error) {
	e, before, after, err := c.changeEvent(ctx, id, occ, scope, d)
	if err != nil || c.noMail {
		return e, nil, err
	}
	notices, err := savedNotices(before, after, c.me, c.s.now())
	return e, c.notices(ctx, notices, err), nil
}

// changeEvent is ChangeEvent's write; it also returns the event's object before and after.
func (c *Client) changeEvent(ctx context.Context, id string, occ *time.Time, scope string, d Draft) (Event, *ical.Calendar, *ical.Calendar, error) {
	checked, err := d.check()
	if err != nil {
		return Event{}, nil, nil, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Event{}, nil, nil, err
	}
	st, err := c.object(ctx, list, id)
	if err != nil {
		return Event{}, nil, nil, err
	}
	target, err := find(list, d.CalendarID)
	if err != nil {
		return Event{}, nil, nil, err
	}
	moving := target.ID != st.cal.ID
	if moving && scope == ScopeThis {
		return Event{}, nil, nil, &FieldError{Field: "calendarId", Reason: "only the whole event moves to another calendar"}
	}
	if st.cal.ReadOnly || target.ReadOnly {
		return Event{}, nil, nil, ErrReadOnly
	}
	if d.ETag != "" && d.ETag != st.etag {
		return Event{}, nil, nil, c.changed(ctx, list, id, occ)
	}
	now := c.s.now()
	s := st.series
	before := &ical.Calendar{Component: copyComponent(s.cal.Component)}
	var answerFor *time.Time
	if scope == ScopeThis && occ != nil && s.repeating() {
		if err := changeThis(s, checked, *occ, c.me, now); err != nil {
			return Event{}, nil, nil, err
		}
		answerFor = occ
	} else {
		var ref *eventTime
		if occ != nil && s.repeating() {
			r, err := s.recurrenceForm(*occ)
			if err != nil {
				return Event{}, nil, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			if ex := s.exception(*occ); ex != nil {
				if r, _, err = span(ex, s.cal); err != nil {
					return Event{}, nil, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
				}
			}
			ref = &r
		}
		if err := changeAll(s, checked, ref, c.me, now); err != nil {
			return Event{}, nil, nil, err
		}
	}
	if c.noMail {
		keepGuests(s.cal, before)
	}
	if !moving {
		if _, err := c.write(ctx, st.path, s.cal, &caldav.PutCalendarObjectOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
			if statusOf(err) == http.StatusPreconditionFailed {
				return Event{}, nil, nil, c.changed(ctx, list, id, occ)
			}
			return Event{}, nil, nil, c.fail(err, true)
		}
		e, err := c.readBack(ctx, st.cal, st.path, answerFor)
		return e, before, s.cal, err
	}
	p := target.path + path.Base(st.path)
	if _, err := c.write(ctx, p, s.cal, &caldav.PutCalendarObjectOptions{IfNoneMatch: "*"}); err != nil {
		return Event{}, nil, nil, c.fail(err, true)
	}
	if err := c.dav.RemoveAll(ctx, st.path, &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
		return Event{}, nil, nil, c.fail(err, true)
	}
	e, err := c.readBack(ctx, target, p, nil)
	return e, before, s.cal, err
}

// DeleteEvent removes the event with id, or with ScopeThis and occ only that occurrence.
// etag, when given, is the copy the delete is based on. It returns the cancellations the
// guests are owed.
func (c *Client) DeleteEvent(ctx context.Context, id string, occ *time.Time, scope, etag string) ([]Notice, error) {
	list, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	st, err := c.object(ctx, list, id)
	if err != nil {
		return nil, err
	}
	if st.cal.ReadOnly {
		return nil, ErrReadOnly
	}
	if etag != "" && etag != st.etag {
		return nil, c.changed(ctx, list, id, occ)
	}
	now := c.s.now()
	var only *time.Time
	if scope == ScopeThis {
		only = occ
	}
	var notices []Notice
	var noticeErr error
	if !c.noMail {
		notices, noticeErr = deletedNotices(st.series, only, c.me, now)
	}
	if scope == ScopeThis && occ != nil && st.series.repeating() {
		if err := deleteThis(st.series, *occ, now); err != nil {
			return nil, err
		}
		if _, err := c.write(ctx, st.path, st.series.cal, &caldav.PutCalendarObjectOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
			if statusOf(err) == http.StatusPreconditionFailed {
				return nil, c.changed(ctx, list, id, occ)
			}
			return nil, c.fail(err, true)
		}
		return c.notices(ctx, notices, noticeErr), nil
	}
	if err := c.dav.RemoveAll(ctx, st.path, &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(st.etag)}); err != nil {
		if statusOf(err) == http.StatusPreconditionFailed {
			return nil, c.changed(ctx, list, id, occ)
		}
		return nil, c.fail(err, true)
	}
	return c.notices(ctx, notices, noticeErr), nil
}

// keepGuests puts back on each event of after the organiser and attendees its counterpart
// in before held, the master's for a new exception: a change from a source without mail
// leaves the guest list as the server holds it.
func keepGuests(after, before *ical.Calendar) {
	old := map[string]*ical.Component{}
	var master *ical.Component
	for _, c := range eventsOf(before) {
		old[ridKey(c)] = c
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			master = c
		}
	}
	for _, c := range eventsOf(after) {
		from := old[ridKey(c)]
		if from == nil {
			from = master
		}
		c.Props.Del(ical.PropOrganizer)
		c.Props.Del(ical.PropAttendee)
		if from == nil {
			continue
		}
		for _, name := range []string{ical.PropOrganizer, ical.PropAttendee} {
			for _, p := range from.Props[name] {
				q := copyProp(p)
				c.Props.Add(&q)
			}
		}
	}
}
