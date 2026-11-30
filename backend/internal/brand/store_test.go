package brand

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// memoryRows is Rows in memory.
type memoryRows struct {
	mu   sync.Mutex
	rows map[string]Row
	fail error
}

func (m *memoryRows) ListBrands(context.Context) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	out := []Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memoryRows) PutBrand(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.Domain] = row
	return nil
}

func (m *memoryRows) DeleteBrand(_ context.Context, domain string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[domain]
	delete(m.rows, domain)
	return ok, nil
}

var testPNG = append(append([]byte{}, pngSignature...), make([]byte, 64)...)

func openStore(t *testing.T) (*Store, *memoryRows) {
	t.Helper()
	rows := &memoryRows{rows: map[string]Row{}}
	s := NewStore(testConfig(t))
	if err := s.Open(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	return s, rows
}

// The dashboard's brand wins over the file's, shows at once, and going back
// shows the file's again.
func TestStoreDashboardOverFile(t *testing.T) {
	s, _ := openStore(t)
	ctx := context.Background()
	if b, origin := s.Served("example.org"); origin != SourceFile || b == nil || !strings.HasPrefix(b.Name, "Example") {
		t.Fatalf("before: %+v %s", b, origin)
	}
	if _, origin := s.Served("example.net"); origin != SourceNone {
		t.Fatalf("unbranded domain: %s", origin)
	}
	if err := s.Put(ctx, Row{Domain: "example.org", Name: "Dashboard Co", Accent: "#0a66c2", Radius: "0.5rem", Logo: testPNG, LogoType: LogoPNG}); err != nil {
		t.Fatal(err)
	}
	b, origin := s.Served("example.org")
	if origin != SourceDashboard || b.Name != "Dashboard Co" || b.Radius != "0.5rem" || b.BrandAccent() != "#0a66c2" || !strings.HasPrefix(b.LogoURL, "/brand/logo/") {
		t.Fatalf("after: %+v %s", b, origin)
	}
	data, contentType, ok := s.BrandLogo(strings.TrimPrefix(b.LogoURL, "/brand/logo/"))
	if !ok || contentType != LogoPNG || string(data) != string(testPNG) {
		t.Errorf("logo: %v %s", ok, contentType)
	}
	if s.BrandFor("Example.ORG").Name != "Dashboard Co" {
		t.Error("BrandFor ignores the dashboard's")
	}
	if err := s.Delete(ctx, "example.org"); err != nil {
		t.Fatal(err)
	}
	if _, origin := s.Served("example.org"); origin != SourceFile {
		t.Errorf("after delete: %s", origin)
	}
	if err := s.Delete(ctx, "example.org"); !errors.Is(err, ErrNoBrand) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestStoreBrandForHost(t *testing.T) {
	s, _ := openStore(t)
	if err := s.Put(context.Background(), Row{Domain: "example.net", Name: "Net Co"}); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{
		"example.net":         "Net Co",
		"mail.example.net":    "Net Co",
		"MAIL.example.net:80": "Net Co",
		"mail.example.org":    "Example </script> Co", // the file's, by its webmail address
		"example.com":         "",
	} {
		got := ""
		if b := s.BrandForHost(host); b != nil {
			got = b.Name
		}
		if got != want {
			t.Errorf("BrandForHost(%q) = %q, want %q", host, got, want)
		}
	}
}

// The page's script, read through the handler, changes as soon as a brand is saved.
func TestStoreServedByHandlerWithoutRestart(t *testing.T) {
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
	if err := s.Put(context.Background(), Row{Domain: "example.net", Name: "Net Co"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get(), `"name":"Net Co"`) {
		t.Error("the saved brand isn't served")
	}
}

func TestStoreWithoutDatabase(t *testing.T) {
	s := NewStore(testConfig(t))
	if err := s.Put(context.Background(), Row{Domain: "example.net", Name: "Net Co"}); err == nil {
		t.Error("saved without a database")
	}
	if _, origin := s.Served("example.org"); origin != SourceFile {
		t.Errorf("file brand without a database: %s", origin)
	}
	rows := &memoryRows{rows: map[string]Row{}, fail: errors.New("database down")}
	if err := s.Open(context.Background(), rows); err == nil {
		t.Error("a failed read reported no error")
	}
}

func TestCheckLogo(t *testing.T) {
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
