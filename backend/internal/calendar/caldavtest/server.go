// Package caldavtest is an in-process CalDAV server for tests: go-webdav's own CalDAV handler
// over calendars kept in memory, for one user. It adds what that handler lacks and real
// servers have: MKCALENDAR, renaming and recolouring a calendar, deleting one, and
// conditional deletes.
package caldavtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// The fake's one user and where it keeps things.
const (
	User      = "alice@example.com"
	Password  = "secret"
	Prefix    = "/dav"
	Principal = Prefix + "/alice/"
	Home      = Principal + "calendars/"
)

// Server is a running fake.
type Server struct {
	*httptest.Server

	mu        sync.Mutex
	calendars map[string]*calendar
	down      bool
	requests  int
	// bearer, when set, is the access token signed in with instead of the password.
	bearer string
}

type calendar struct {
	cal     caldav.Calendar
	objects map[string]caldav.CalendarObject
}

// New starts a fake with no calendars, stopped when the test ends. It answers
// /.well-known/caldav with a redirect, as real servers do.
func New(t testing.TB) *Server {
	s := &Server{calendars: map[string]*calendar{}}
	handler := &caldav.Handler{Backend: backend{s}, Prefix: Prefix}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests++
		down, bearer := s.down, s.bearer
		s.mu.Unlock()
		if down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		user, password, ok := r.BasicAuth()
		if bearer != "" {
			// Signed in as a provider's server does: the access token, no password.
			ok = r.Header.Get("Authorization") == "Bearer "+bearer
		} else {
			ok = ok && user == User && password == Password
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "MKCALENDAR":
			s.mkcalendar(w, r)
		case r.Method == "PROPPATCH" && s.isCalendar(r.URL.Path):
			s.proppatch(w, r)
		case r.Method == http.MethodDelete && r.Header.Get("If-Match") != "":
			if err := s.checkMatch(r.URL.Path, r.Header.Get("If-Match")); err != nil {
				http.Error(w, err.Error(), http.StatusPreconditionFailed)
				return
			}
			handler.ServeHTTP(w, r)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// SetBearer makes the fake take only the access token, as a provider's server does, or the
// password again with "".
func (s *Server) SetBearer(token string) {
	s.mu.Lock()
	s.bearer = token
	s.mu.Unlock()
}

// Endpoint is the CalDAV address to configure.
func (s *Server) Endpoint() string { return s.URL + Prefix + "/" }

// SetDown makes every request fail with 503, or work again.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	s.down = down
	s.mu.Unlock()
}

// Requests counts the requests the fake has had.
func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// AddTaskList makes a calendar named id that holds tasks only, as a phone's reminders list
// is, and returns its path.
func (s *Server) AddTaskList(id, name string) string {
	p := s.AddCalendar(id, name, "", false)
	s.mu.Lock()
	s.calendars[p].cal.SupportedComponentSet = []string{ical.CompToDo}
	s.mu.Unlock()
	return p
}

// AddCalendar makes a calendar named id and returns its path.
func (s *Server) AddCalendar(id, name, color string, readOnly bool) string {
	p := Home + id + "/"
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calendars[p] = &calendar{cal: caldav.Calendar{Path: p, Name: name, Color: color, ReadOnly: readOnly, SupportedComponentSet: []string{ical.CompEvent}}, objects: map[string]caldav.CalendarObject{}}
	return p
}

// Calendars returns the calendars the fake holds, by path.
func (s *Server) Calendars() []caldav.Calendar {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []caldav.Calendar
	for _, c := range s.calendars {
		out = append(out, c.cal)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Put stores an iCalendar text as the object name in the calendar at calendarPath, as
// another client would, and returns its path.
func (s *Server) Put(t testing.TB, calendarPath, name, text string) string {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(text)).Decode()
	if err != nil {
		t.Fatalf("caldavtest: decode %s: %v", name, err)
	}
	co, err := backend{s}.PutCalendarObject(context.Background(), calendarPath+name, cal, &caldav.PutCalendarObjectOptions{})
	if err != nil {
		t.Fatalf("caldavtest: put %s: %v", name, err)
	}
	return co.Path
}

// Object returns the object at p as iCalendar text, false when there is none.
func (s *Server) Object(p string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.calendars[path.Dir(p)+"/"]
	if !ok {
		return "", false
	}
	co, ok := c.objects[p]
	if !ok {
		return "", false
	}
	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(co.Data); err != nil {
		return "", false
	}
	return b.String(), true
}

// Objects returns the paths of the objects in the calendar at calendarPath.
func (s *Server) Objects(calendarPath string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	if c, ok := s.calendars[calendarPath]; ok {
		for p := range c.objects {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) isCalendar(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.calendars[withSlash(p)]
	return ok
}

func (s *Server) checkMatch(p, ifMatch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.calendars[path.Dir(p)+"/"]
	if !ok {
		return nil
	}
	co, ok := c.objects[p]
	if !ok {
		return nil
	}
	match, err := webdav.ConditionalMatch(ifMatch).MatchETag(co.ETag)
	if err != nil || !match {
		return errors.New("stale ETag")
	}
	return nil
}

// props is the part of MKCALENDAR and PROPPATCH bodies the fake reads.
type props struct {
	Sets []struct {
		Name  string `xml:"prop>displayname"`
		Color string `xml:"prop>calendar-color"`
		Comps []struct {
			Name string `xml:"name,attr"`
		} `xml:"prop>supported-calendar-component-set>comp"`
	} `xml:"set"`
	Removes []struct {
		Color *struct{} `xml:"prop>calendar-color"`
	} `xml:"remove"`
}

func (s *Server) mkcalendar(w http.ResponseWriter, r *http.Request) {
	var body props
	if err := xml.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p := withSlash(r.URL.Path)
	if !strings.HasPrefix(p, Home) || strings.Count(strings.TrimPrefix(p, Home), "/") != 1 {
		http.Error(w, "not here", http.StatusForbidden)
		return
	}
	if s.isCalendar(p) {
		http.Error(w, "exists", http.StatusMethodNotAllowed)
		return
	}
	name, color := "", ""
	var comps []string
	for _, set := range body.Sets {
		name, color = set.Name, set.Color
		for _, c := range set.Comps {
			comps = append(comps, c.Name)
		}
	}
	s.AddCalendar(strings.TrimSuffix(strings.TrimPrefix(p, Home), "/"), name, color, false)
	if comps != nil {
		s.mu.Lock()
		s.calendars[p].cal.SupportedComponentSet = comps
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) proppatch(w http.ResponseWriter, r *http.Request) {
	var body props
	if err := xml.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p := withSlash(r.URL.Path)
	s.mu.Lock()
	c := s.calendars[p]
	status := "HTTP/1.1 200 OK"
	if c.cal.ReadOnly {
		status = "HTTP/1.1 403 Forbidden"
	} else {
		for _, set := range body.Sets {
			if set.Name != "" {
				c.cal.Name = set.Name
			}
			if set.Color != "" {
				c.cal.Color = set.Color
			}
		}
		for _, remove := range body.Removes {
			if remove.Color != nil {
				c.cal.Color = ""
			}
		}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>%s</D:href><D:propstat><D:prop/><D:status>%s</D:status></D:propstat></D:response></D:multistatus>`, p, status)
}

func withSlash(p string) string {
	if strings.HasSuffix(p, "/") {
		return p
	}
	return p + "/"
}

// backend is go-webdav's CalDAV backend over the fake's memory.
type backend struct{ s *Server }

func (b backend) CurrentUserPrincipal(context.Context) (string, error) { return Principal, nil }

func (b backend) CalendarHomeSetPath(context.Context) (string, error) { return Home, nil }

func (b backend) CreateCalendar(_ context.Context, cal *caldav.Calendar) error {
	p := withSlash(cal.Path)
	b.s.AddCalendar(strings.TrimSuffix(strings.TrimPrefix(p, Home), "/"), cal.Name, cal.Color, false)
	return nil
}

func (b backend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	return b.s.Calendars(), nil
}

func (b backend) GetCalendar(_ context.Context, p string) (*caldav.Calendar, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	c, ok := b.s.calendars[withSlash(p)]
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such calendar"))
	}
	cal := c.cal
	return &cal, nil
}

func (b backend) GetCalendarObject(_ context.Context, p string, _ *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	c, ok := b.s.calendars[path.Dir(p)+"/"]
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such calendar"))
	}
	co, ok := c.objects[p]
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	return &co, nil
}

func (b backend) ListCalendarObjects(_ context.Context, p string, _ *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	c, ok := b.s.calendars[withSlash(p)]
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such calendar"))
	}
	var out []caldav.CalendarObject
	for _, co := range c.objects {
		out = append(out, co)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// QueryCalendarObjects answers every object in the calendar: the client expands repeats
// and picks the range itself, so a server that answers more than asked is harmless.
func (b backend) QueryCalendarObjects(ctx context.Context, p string, _ *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	return b.ListCalendarObjects(ctx, p, nil)
}

func (b backend) PutCalendarObject(_ context.Context, p string, data *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	var text bytes.Buffer
	if err := ical.NewEncoder(&text).Encode(data); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	c, ok := b.s.calendars[path.Dir(p)+"/"]
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusConflict, errors.New("no such calendar"))
	}
	if c.cal.ReadOnly {
		return nil, webdav.NewHTTPError(http.StatusForbidden, errors.New("read-only calendar"))
	}
	old, exists := c.objects[p]
	if opts.IfNoneMatch.IsSet() && exists {
		return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("exists"))
	}
	if opts.IfMatch.IsSet() {
		match, err := opts.IfMatch.MatchETag(old.ETag)
		if !exists || err != nil || !match {
			return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("stale ETag"))
		}
	}
	sum := sha256.Sum256(text.Bytes())
	co := caldav.CalendarObject{Path: p, ModTime: time.Now().UTC(), ContentLength: int64(text.Len()), ETag: hex.EncodeToString(sum[:8]), Data: data}
	c.objects[p] = co
	return &co, nil
}

// DeleteCalendarObject also deletes calendars, which go-webdav's handler sends the same way.
func (b backend) DeleteCalendarObject(_ context.Context, p string) error {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if c, ok := b.s.calendars[withSlash(p)]; ok {
		if c.cal.ReadOnly {
			return webdav.NewHTTPError(http.StatusForbidden, errors.New("read-only calendar"))
		}
		delete(b.s.calendars, withSlash(p))
		return nil
	}
	c, ok := b.s.calendars[path.Dir(p)+"/"]
	if !ok {
		return webdav.NewHTTPError(http.StatusNotFound, errors.New("no such calendar"))
	}
	if c.cal.ReadOnly {
		return webdav.NewHTTPError(http.StatusForbidden, errors.New("read-only calendar"))
	}
	if _, ok := c.objects[p]; !ok {
		return webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	delete(c.objects, p)
	return nil
}
