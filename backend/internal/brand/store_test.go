package brand

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// memoryRows is Rows in memory, with the database's rules: unique names in
// any case, and one brand per host, domain or user.
type memoryRows struct {
	mu     sync.Mutex
	next   int
	rows   map[string]Row
	assign map[[2]string]string // kind and name to brand id
	fail   error
}

func newMemoryRows() *memoryRows {
	return &memoryRows{rows: map[string]Row{}, assign: map[[2]string]string{}}
}

func (m *memoryRows) ListBrands(context.Context) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	out := []Row{}
	for _, r := range m.rows {
		r.Hosts, r.Domains, r.Users = nil, nil, nil
		for key, id := range m.assign {
			if id != r.ID {
				continue
			}
			switch key[0] {
			case kindHost:
				r.Hosts = append(r.Hosts, key[1])
			case kindDomain:
				r.Domains = append(r.Domains, key[1])
			case kindUser:
				r.Users = append(r.Users, key[1])
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (m *memoryRows) taken(name, except string) bool {
	for id, r := range m.rows {
		if id != except && strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

func (m *memoryRows) CreateBrand(_ context.Context, row Row) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.taken(row.Name, "") {
		return "", ErrNameTaken
	}
	m.next++
	row.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", m.next)
	m.rows[row.ID] = row
	return row.ID, nil
}

func (m *memoryRows) UpdateBrand(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[row.ID]; !ok {
		return ErrNoBrand
	}
	if m.taken(row.Name, row.ID) {
		return ErrNameTaken
	}
	m.rows[row.ID] = row
	return nil
}

func (m *memoryRows) DeleteBrand(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[id]
	delete(m.rows, id)
	for key, owner := range m.assign {
		if owner == id {
			delete(m.assign, key)
		}
	}
	return ok, nil
}

func (m *memoryRows) AssignBrand(_ context.Context, id string, hosts, domains, users []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[id]; !ok {
		return ErrNoBrand
	}
	for key, owner := range m.assign {
		if owner == id {
			delete(m.assign, key)
		}
	}
	for kind, names := range map[string][]string{kindHost: hosts, kindDomain: domains, kindUser: users} {
		for _, n := range names {
			m.assign[[2]string{kind, n}] = id
		}
	}
	return nil
}

var testPNG = append(append([]byte{}, pngSignature...), make([]byte, 64)...)

func openStore(t *testing.T) (*Store, *memoryRows) {
	t.Helper()
	rows := newMemoryRows()
	s := NewStore(testConfig(t))
	if err := s.Open(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	return s, rows
}

// create makes a dashboard brand given hosts, domains and users.
func create(t *testing.T, s *Store, row Row, hosts, domains, users []string) string {
	t.Helper()
	ctx := context.Background()
	id, err := s.Create(ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Assign(ctx, id, hosts, domains, users); err != nil {
		t.Fatal(err)
	}
	return id
}

func nameOf(b *config.Brand) string {
	if b == nil {
		return ""
	}
	return b.Name
}

// A brand given a domain shows at once, names are unique in any case, and
// deleting it leaves the domain without one. The operator file's brand isn't
// read for display.
func TestStoreBrands(t *testing.T) {
	t.Parallel()
	s, _ := openStore(t)
	ctx := context.Background()
	if b := s.BrandFor("example.org"); b != nil {
		t.Fatalf("the operator file's brand is served: %+v", b)
	}
	id := create(t, s, Row{Name: "Dashboard Co", Accent: "#0a66c2", Radius: "0.5rem", Logo: testPNG, LogoType: LogoPNG, Language: "de"}, nil, []string{"example.org"}, nil)
	b := s.BrandFor("Example.ORG")
	if b == nil || b.Name != "Dashboard Co" || b.Radius != "0.5rem" || b.BrandAccent() != "#0a66c2" || b.Language != "de" || !strings.HasPrefix(b.LogoURL, "/brand/logo/") {
		t.Fatalf("after: %+v", b)
	}
	data, contentType, ok := s.BrandLogo(strings.TrimPrefix(b.LogoURL, "/brand/logo/"))
	if !ok || contentType != LogoPNG || string(data) != string(testPNG) {
		t.Errorf("logo: %v %s", ok, contentType)
	}
	if list := s.List(); len(list) != 1 || list[0].ID != id {
		t.Errorf("list = %+v", list)
	}
	if _, err := s.Create(ctx, Row{Name: "dashboard co"}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("a second brand of the same name: %v", err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if b := s.BrandFor("example.org"); b != nil {
		t.Errorf("after delete: %+v", b)
	}
	if err := s.Delete(ctx, id); !errors.Is(err, ErrNoBrand) {
		t.Errorf("delete twice: %v", err)
	}
}

// The operator file's brand is copied in once, with its look, logo and
// language, given to its webmail host and domain; a later start copies
// nothing, a brand already of its name stops the copy, and a host or domain
// another brand has stays there.
func TestCopyFileBrands(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	s, rows := openStore(t)
	if err := s.CopyFileBrands(ctx, logger); err != nil {
		t.Fatal(err)
	}
	list := s.List()
	if len(list) != 1 || list[0].Brand.Name != "Example </script> Co" || list[0].Brand.BrandAccent() != "#0a66c2" ||
		!strings.HasPrefix(list[0].Brand.LogoURL, "/brand/logo/") || fmt.Sprint(list[0].Hosts) != "[mail.example.org]" ||
		fmt.Sprint(list[0].Domains) != "[example.org]" {
		t.Fatalf("copied = %+v", list)
	}
	if b := s.BrandForHost("mail.example.org"); b == nil || b.Name != "Example </script> Co" {
		t.Errorf("host after the copy = %+v", b)
	}
	if err := s.CopyFileBrands(ctx, logger); err != nil {
		t.Fatal(err)
	}
	if n := len(rows.rows); n != 1 {
		t.Errorf("%d brands after a second start, want 1", n)
	}

	// A brand already of that name, in another case: nothing is copied.
	s, rows = openStore(t)
	create(t, s, Row{Name: "EXAMPLE </SCRIPT> CO"}, nil, nil, nil)
	if err := s.CopyFileBrands(ctx, logger); err != nil {
		t.Fatal(err)
	}
	if n := len(rows.rows); n != 1 {
		t.Errorf("%d brands with the name taken, want 1", n)
	}

	// The host belongs to another brand: the copy gets only the domain.
	s, _ = openStore(t)
	create(t, s, Row{Name: "Host Co"}, []string{"mail.example.org"}, nil, nil)
	if err := s.CopyFileBrands(ctx, logger); err != nil {
		t.Fatal(err)
	}
	for _, l := range s.List() {
		if l.Brand.Name == "Example </script> Co" && (len(l.Hosts) != 0 || fmt.Sprint(l.Domains) != "[example.org]") {
			t.Errorf("copied over a taken host: %+v", l)
		}
	}
	if b := s.BrandForHost("mail.example.org"); b == nil || b.Name != "Host Co" {
		t.Errorf("the taken host moved: %+v", b)
	}
}

// Giving a host, domain or person to a brand takes it from the one that had it.
func TestStoreAssignMoves(t *testing.T) {
	t.Parallel()
	s, _ := openStore(t)
	first := create(t, s, Row{Name: "First Co"}, []string{"mail.example.net"}, []string{"example.net"}, []string{"alice@example.net"})
	create(t, s, Row{Name: "Second Co"}, []string{"mail.example.net"}, nil, []string{"alice@example.net"})
	if got := nameOf(s.BrandForHost("mail.example.net")); got != "Second Co" {
		t.Errorf("host = %q", got)
	}
	if got := nameOf(s.BrandForPerson("alice@example.net")); got != "Second Co" {
		t.Errorf("person = %q", got)
	}
	l, ok := s.Listed(first)
	if !ok || len(l.Hosts) != 0 || len(l.Users) != 0 || len(l.Domains) != 1 {
		t.Errorf("the first brand after the move = %+v", l)
	}
}

// TestBrandChoiceVectors: the server's side of the brand choice vectors. The
// session's brand is the person's own, else their domain's; the host's is
// what /brand.js gives; the most specific wins and nothing falls through to
// another person's or host's.
func TestBrandChoiceVectors(t *testing.T) {
	t.Parallel()
	s, _ := openStore(t)
	create(t, s, Row{Name: "Host Co"}, []string{"mail.example.net"}, nil, nil)
	create(t, s, Row{Name: "Domain Co"}, nil, []string{"example.com"}, nil)
	create(t, s, Row{Name: "Alice Co"}, nil, nil, []string{"alice@example.com", "carol@example.edu"})
	for _, tc := range []struct {
		host, person      string
		wantHost, wantFor string // "" for none
	}{
		// Host has a brand; the person's own brand wins over their domain's.
		{host: "mail.example.net", person: "alice@example.com", wantHost: "Host Co", wantFor: "Alice Co"},
		// Host has a brand; the person has only their domain's.
		{host: "mail.example.net", person: "bob@example.com", wantHost: "Host Co", wantFor: "Domain Co"},
		// Host has a brand; the person has none: the host's shows.
		{host: "MAIL.example.net:8443", person: "dave@example.edu", wantHost: "Host Co"},
		// Host has no brand; the person's own, without a branded domain.
		{host: "webmail.example.edu", person: "Carol@Example.edu", wantFor: "Alice Co"},
		// Host has no brand; the person's domain's.
		{host: "webmail.example.edu", person: "bob@example.com", wantFor: "Domain Co"},
		// Neither: the default.
		{host: "webmail.example.edu", person: "dave@example.edu"},
		// The operator file's brand isn't read.
		{host: "mail.example.org", person: "erin@example.org"},
	} {
		if got := nameOf(s.BrandForHost(tc.host)); got != tc.wantHost {
			t.Errorf("host %s: %q, want %q", tc.host, got, tc.wantHost)
		}
		if got := nameOf(s.BrandForPerson(tc.person)); got != tc.wantFor {
			t.Errorf("person %s: %q, want %q", tc.person, got, tc.wantFor)
		}
	}
	// A host with no brand of its own takes the longest given domain it is
	// or is under; its own brand still wins.
	create(t, s, Row{Name: "Mail Co"}, nil, []string{"mail.example.com"}, nil)
	create(t, s, Row{Name: "Own Co"}, []string{"webmail.example.com"}, nil, nil)
	for host, want := range map[string]string{
		"example.com":              "Domain Co",
		"MAIL.example.com:443":     "Mail Co",
		"eu.mail.example.com":      "Mail Co",
		"other.example.com":        "Domain Co",
		"webmail.example.com":      "Own Co",
		"notexample.com":           "",
		"mail.example.org":         "",
		"sub.mail.example.org":     "",
		"mail.example.com.example": "",
	} {
		if got := nameOf(s.BrandForHost(host)); got != want {
			t.Errorf("host %s: %q, want %q", host, got, want)
		}
	}
}

// The page's script, read through the handler, changes as soon as a brand is given the host.
func TestStoreServedByHandlerWithoutRestart(t *testing.T) {
	t.Parallel()
	s, _ := openStore(t)
	h := Handler(s, "")
	get := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mail.example.net/brand.js", nil))
		return rec.Body.String()
	}
	if strings.Contains(get(), "Net Co") {
		t.Fatal("brand before it was saved")
	}
	create(t, s, Row{Name: "Net Co"}, []string{"mail.example.net"}, nil, nil)
	if !strings.Contains(get(), `"name":"Net Co"`) {
		t.Error("the saved brand isn't served")
	}
}

func TestStoreWithoutDatabase(t *testing.T) {
	t.Parallel()
	s := NewStore(testConfig(t))
	if _, err := s.Create(context.Background(), Row{Name: "Net Co"}); err == nil {
		t.Error("saved without a database")
	}
	if b := s.BrandFor("example.org"); b != nil {
		t.Errorf("a brand without a database: %+v", b)
	}
	rows := newMemoryRows()
	rows.fail = errors.New("database down")
	if err := s.Open(context.Background(), rows); err == nil {
		t.Error("a failed read reported no error")
	}
}

func TestCheckLogo(t *testing.T) {
	t.Parallel()
	plain := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#0a66c2"/></svg>`
	for name, tc := range map[string]struct {
		data string
		want string
	}{
		"png":                    {string(testPNG), LogoPNG},
		"svg":                    {plain, LogoSVG},
		"svg with an xml prolog": {`<?xml version="1.0"?>` + plain, LogoSVG},
		"empty":                  {"", ""},
		"gif":                    {"GIF89a....", ""},
		"script":                 {`<svg><script>alert(1)</script></svg>`, ""},
		"handler":                {`<svg onload="alert(1)"></svg>`, ""},
		"script url":             {`<svg><a href="javascript:alert(1)"/></svg>`, ""},
		"outside image":          {`<svg><image href="https://example.com/x.png"/></svg>`, ""},
		"embedded document":      {`<svg><foreignObject><p>x</p></foreignObject></svg>`, ""},
		"too large":              {strings.Repeat(" ", MaxLogo) + plain, ""},
	} {
		got, err := CheckLogo([]byte(tc.data))
		var refused *ErrLogo
		if got != tc.want || (tc.want == "" && !errors.As(err, &refused)) {
			t.Errorf("%s: %q, %v; want %q", name, got, err, tc.want)
		}
	}
}
