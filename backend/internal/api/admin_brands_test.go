package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/brand"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/provider"
	"github.com/imapio/webmail/backend/internal/secrets/secretstest"
)

// memoryBrandRows is brand.Rows in memory, with the database's rules: unique
// names in any case, and one brand per host, domain or user.
type memoryBrandRows struct {
	mu     sync.Mutex
	next   int
	rows   map[string]brand.Row
	assign map[[2]string]string // kind and name to brand id
}

func newMemoryBrandRows() *memoryBrandRows {
	return &memoryBrandRows{rows: map[string]brand.Row{}, assign: map[[2]string]string{}}
}

func (m *memoryBrandRows) ListBrands(context.Context) ([]brand.Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []brand.Row{}
	for _, r := range m.rows {
		r.Hosts, r.Domains, r.Users = nil, nil, nil
		for key, id := range m.assign {
			if id != r.ID {
				continue
			}
			switch key[0] {
			case "host":
				r.Hosts = append(r.Hosts, key[1])
			case "domain":
				r.Domains = append(r.Domains, key[1])
			case "user":
				r.Users = append(r.Users, key[1])
			}
		}
		slices.Sort(r.Hosts)
		slices.Sort(r.Domains)
		slices.Sort(r.Users)
		out = append(out, r)
	}
	return out, nil
}

func (m *memoryBrandRows) taken(name, except string) bool {
	for id, r := range m.rows {
		if id != except && strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

func (m *memoryBrandRows) CreateBrand(_ context.Context, row brand.Row) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.taken(row.Name, "") {
		return "", brand.ErrNameTaken
	}
	m.next++
	row.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", m.next)
	m.rows[row.ID] = row
	return row.ID, nil
}

func (m *memoryBrandRows) UpdateBrand(_ context.Context, row brand.Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[row.ID]; !ok {
		return brand.ErrNoBrand
	}
	if m.taken(row.Name, row.ID) {
		return brand.ErrNameTaken
	}
	m.rows[row.ID] = row
	return nil
}

func (m *memoryBrandRows) DeleteBrand(_ context.Context, id string) (bool, error) {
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

func (m *memoryBrandRows) AssignBrand(_ context.Context, id string, hosts, domains, users []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[id]; !ok {
		return brand.ErrNoBrand
	}
	for key, owner := range m.assign {
		if owner == id {
			delete(m.assign, key)
		}
	}
	for kind, names := range map[string][]string{"host": hosts, "domain": domains, "user": users} {
		for _, n := range names {
			m.assign[[2]string{kind, n}] = id
		}
	}
	return nil
}

// serveAs sends req as userID and returns the status and decoded body.
func serveAs(t *testing.T, h http.Handler, userID string, req *http.Request) (int, map[string]any, []any) {
	t.Helper()
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var object map[string]any
	var list []any
	if rec.Body.Len() > 0 {
		target := any(&object)
		if strings.HasPrefix(rec.Body.String(), "[") {
			target = &list
		}
		if err := json.Unmarshal(rec.Body.Bytes(), target); err != nil {
			t.Fatalf("%s %s: %v: %s", req.Method, req.URL, err, rec.Body)
		}
	}
	return rec.Code, object, list
}

// brandRequest is a multipart POST or PUT of a brand.
func brandRequest(t *testing.T, method, path string, fields map[string]string, logo []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := form.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if logo != nil {
		part, err := form.CreateFormFile("logo", "logo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(logo); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func assignRequest(t *testing.T, id string, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/brands/"+id+"/assignments", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

var adminPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

const fileBrandConfig = `
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
    brand: {name: "Org Co", accent: "#0a66c2"}
`

func TestBrandAdmin(t *testing.T) {
	store := brand.NewStore(mustParseConfig(t, fileBrandConfig))
	if err := store.Open(context.Background(), newMemoryBrandRows()); err != nil {
		t.Fatal(err)
	}
	h := NewBrandAdminHandlers(BrandAdmin{Auth: &mailAdminAuth{}, Brands: store})

	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands", nil),
		brandRequest(t, http.MethodPost, "/api/v1/admin/brands", map[string]string{"name": "Net Co"}, nil),
		httptest.NewRequest(http.MethodDelete, "/api/v1/admin/brands/x", nil),
	} {
		if status, body, _ := serveAs(t, h, "someone-else", req); status != http.StatusForbidden || body["error"] != "administrator_required" {
			t.Errorf("%s as a non-administrator = %d %v", req.Method, status, body)
		}
	}

	// The file's brand is listed, read-only, with its entry's host and domains.
	_, _, list := serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands", nil))
	if len(list) != 1 {
		t.Fatalf("list = %v", list)
	}
	file := list[0].(map[string]any)
	if file["source"] != "file" || file["name"] != "Org Co" || fmt.Sprint(file["hosts"]) != "[mail.example.org]" ||
		fmt.Sprint(file["domains"]) != "[example.org]" || fmt.Sprint(file["users"]) != "[]" {
		t.Fatalf("file brand = %v", file)
	}
	fileID := file["id"].(string)
	for _, req := range []*http.Request{
		brandRequest(t, http.MethodPut, "/api/v1/admin/brands/"+fileID, map[string]string{"name": "x"}, nil),
		httptest.NewRequest(http.MethodDelete, "/api/v1/admin/brands/"+fileID, nil),
		assignRequest(t, fileID, `{"hosts":[],"domains":[],"users":[]}`),
	} {
		if status, body, _ := serveAs(t, h, adminID, req); status != http.StatusConflict || body["error"] != "brand_from_file" {
			t.Errorf("%s of a file brand = %d %v", req.Method, status, body)
		}
	}

	status, body, _ := serveAs(t, h, adminID, brandRequest(t, http.MethodPost, "/api/v1/admin/brands",
		map[string]string{"name": "Net Co", "accent": "#0A66C2", "radius": "0.5rem"}, adminPNG))
	if status != http.StatusCreated || body["source"] != "dashboard" || body["name"] != "Net Co" || body["accent"] != "#0a66c2" ||
		body["radius"] != "0.5rem" || !strings.HasPrefix(fmt.Sprint(body["logoUrl"]), "/brand/logo/") || fmt.Sprint(body["hosts"]) != "[]" {
		t.Fatalf("created = %d %v", status, body)
	}
	id := body["id"].(string)
	logoURL := body["logoUrl"]
	for _, name := range []string{"net co", "Org Co"} {
		status, body, _ := serveAs(t, h, adminID, brandRequest(t, http.MethodPost, "/api/v1/admin/brands", map[string]string{"name": name}, nil))
		if status != http.StatusConflict || body["error"] != "brand_name_taken" {
			t.Errorf("a second %q = %d %v", name, status, body)
		}
	}

	// Given a host and a domain, it shows there without a restart, over the file's.
	status, body, _ = serveAs(t, h, adminID, assignRequest(t, id, `{"hosts":["MAIL.example.net","mail.example.org"],"domains":["example.org."],"users":["Bob@example.org"]}`))
	if status != 200 || fmt.Sprint(body["hosts"]) != "[mail.example.net mail.example.org]" || fmt.Sprint(body["domains"]) != "[example.org]" ||
		fmt.Sprint(body["users"]) != "[bob@example.org]" {
		t.Fatalf("assigned = %d %v", status, body)
	}
	if b := store.BrandForHost("mail.example.org"); b == nil || b.Name != "Net Co" {
		t.Errorf("host brand = %+v, want the dashboard's over the file's", b)
	}
	if b := store.BrandFor("example.org"); b == nil || b.Name != "Net Co" {
		t.Errorf("domain brand = %+v, want the dashboard's over the file's", b)
	}
	for field, body := range map[string]string{
		"users":   `{"users":["carol@example.org"]}`,
		"hosts":   `{"hosts":["https://mail.example.net"]}`,
		"domains": `{"domains":["a b"]}`,
	} {
		status, got, _ := serveAs(t, h, adminID, assignRequest(t, id, body))
		if status != 400 || got["error"] != "invalid_request" || got["field"] != field {
			t.Errorf("bad %s = %d %v", field, status, got)
		}
	}

	// Another brand given the same host takes it.
	_, other, _ := serveAs(t, h, adminID, brandRequest(t, http.MethodPost, "/api/v1/admin/brands", map[string]string{"name": "Other Co"}, nil))
	otherID := other["id"].(string)
	if status, body, _ := serveAs(t, h, adminID, assignRequest(t, otherID, `{"hosts":["mail.example.net"]}`)); status != 200 || fmt.Sprint(body["hosts"]) != "[mail.example.net]" {
		t.Fatalf("moved = %d %v", status, body)
	}
	_, _, list = serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands", nil))
	for _, item := range list {
		b := item.(map[string]any)
		if b["id"] == id && fmt.Sprint(b["hosts"]) != "[mail.example.org]" {
			t.Errorf("the first brand kept the host it lost: %v", b)
		}
	}

	// Saving again without a logo keeps it; removeLogo drops it.
	path := "/api/v1/admin/brands/" + id
	_, body, _ = serveAs(t, h, adminID, brandRequest(t, http.MethodPut, path, map[string]string{"name": "Net Co 2"}, nil))
	if body["logoUrl"] != logoURL || body["accent"] != nil || body["name"] != "Net Co 2" || fmt.Sprint(body["domains"]) != "[example.org]" {
		t.Errorf("kept logo = %v", body)
	}
	_, body, _ = serveAs(t, h, adminID, brandRequest(t, http.MethodPut, path, map[string]string{"name": "Net Co 2", "removeLogo": "true"}, nil))
	if body["logoUrl"] != nil {
		t.Errorf("removed logo = %v", body)
	}
	if status, body, _ := serveAs(t, h, adminID, brandRequest(t, http.MethodPut, path, map[string]string{"name": "other co"}, nil)); status != http.StatusConflict || body["error"] != "brand_name_taken" {
		t.Errorf("renamed onto another = %d %v", status, body)
	}

	for name, tc := range map[string]struct {
		fields map[string]string
		logo   []byte
		field  string
	}{
		"no name":      {map[string]string{}, nil, "name"},
		"long name":    {map[string]string{"name": strings.Repeat("x", 65)}, nil, "name"},
		"bad accent":   {map[string]string{"name": "x", "accent": "blue"}, nil, "accent"},
		"bad radius":   {map[string]string{"name": "x", "radius": "5px"}, nil, "radius"},
		"gif logo":     {map[string]string{"name": "x"}, []byte("GIF89a"), "logo"},
		"script logo":  {map[string]string{"name": "x"}, []byte(`<svg><script>alert(1)</script></svg>`), "logo"},
		"logo too big": {map[string]string{"name": "x"}, append(bytes.Repeat([]byte(" "), brand.MaxLogo), []byte("<svg/>")...), "logo"},
	} {
		status, body, _ := serveAs(t, h, adminID, brandRequest(t, http.MethodPut, path, tc.fields, tc.logo))
		if status != 400 || body["error"] != "invalid_request" || body["field"] != tc.field {
			t.Errorf("%s = %d %v", name, status, body)
		}
	}
	huge := brandRequest(t, http.MethodPut, path, map[string]string{"name": "x"}, bytes.Repeat([]byte("x"), maxBrandForm+1))
	if status, body, _ := serveAs(t, h, adminID, huge); status != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized form = %d %v", status, body)
	}

	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, path, nil)); status != 204 {
		t.Errorf("delete = %d", status)
	}
	if b := store.BrandFor("example.org"); b == nil || b.Name != "Org Co" {
		t.Errorf("after delete the domain shows %+v, want the file's", b)
	}
	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, path, nil)); status != 404 {
		t.Errorf("delete twice = %d", status)
	}
}

func mustParseConfig(t *testing.T, yaml string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type memoryProviderSettings struct {
	mu   sync.Mutex
	rows map[string]provider.Setting
}

func (m *memoryProviderSettings) ListSettings(context.Context) ([]provider.Setting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []provider.Setting{}
	for _, s := range m.rows {
		out = append(out, s)
	}
	return out, nil
}

func (m *memoryProviderSettings) PutSetting(_ context.Context, s provider.Setting) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.UpdatedAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	m.rows[s.Provider] = s
	return nil
}

func (m *memoryProviderSettings) DeleteSetting(_ context.Context, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[name]
	delete(m.rows, name)
	return ok, nil
}

func TestProviderAdmin(t *testing.T) {
	// Accepts one registration; names the secret as wrong otherwise.
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("client_id") == "app-id" && r.PostForm.Get("client_secret") == "App-secret-value-1" {
			fmt.Fprint(w, `{"access_token":"t","token_type":"Bearer"}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.","error_codes":[7000215]}`)
	}))
	t.Cleanup(token.Close)
	set := provider.NewSet(nil)
	store := provider.NewStore(mustParseConfig(t, ""), secretstest.Keyring(t), set,
		provider.WithTestEndpoint(func(string, string) string { return token.URL }))
	if err := store.Open(context.Background(), &memoryProviderSettings{rows: map[string]provider.Setting{}}); err != nil {
		t.Fatal(err)
	}
	h := NewProviderAdminHandlers(ProviderAdmin{Auth: &mailAdminAuth{}, Providers: store, Webmails: func() []string { return []string{"https://mail.example.com"} }})
	jsonReq := func(method, path string, body any) *http.Request {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return httptest.NewRequest(method, path, bytes.NewReader(data))
	}

	if status, body, _ := serveAs(t, h, "someone-else", httptest.NewRequest(http.MethodGet, "/api/v1/admin/providers", nil)); status != 403 || body["error"] != "administrator_required" {
		t.Errorf("as a non-administrator = %d %v", status, body)
	}
	_, _, list := serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, "/api/v1/admin/providers", nil))
	if len(list) != 2 {
		t.Fatalf("providers = %v", list)
	}
	google := list[0].(map[string]any)
	if google["provider"] != "google" || google["configured"] != false || google["source"] != "none" || google["tenant"] != nil ||
		fmt.Sprint(google["redirectUris"]) != "[https://mail.example.com/api/v1/auth/providers/google/callback]" || google["consoleUrl"] == "" {
		t.Errorf("google = %v", google)
	}

	_, body, _ := serveAs(t, h, adminID, jsonReq("POST", "/api/v1/admin/providers/microsoft/test", map[string]any{"clientId": "app-id", "secret": "wrong"}))
	if body["ok"] != false || body["problem"] != "secret" {
		t.Errorf("wrong secret test = %v", body)
	}
	_, body, _ = serveAs(t, h, adminID, jsonReq("POST", "/api/v1/admin/providers/microsoft/test", map[string]any{"clientId": "app-id"}))
	if body["problem"] != "secret" {
		t.Errorf("test without a stored secret = %v", body)
	}
	status, body, _ := serveAs(t, h, adminID, jsonReq("PUT", "/api/v1/admin/providers/microsoft", map[string]any{"clientId": "app-id", "secret": "wrong"}))
	if status != 422 || body["error"] != "provider_test_failed" || body["problem"] != "secret" {
		t.Errorf("save a wrong secret = %d %v", status, body)
	}
	status, body, _ = serveAs(t, h, adminID, jsonReq("PUT", "/api/v1/admin/providers/microsoft", map[string]any{"clientId": "app-id", "secret": "App-secret-value-1", "tenant": "Organizations"}))
	if status != 200 || body["source"] != "dashboard" || body["tenant"] != "organizations" || body["secretSetAt"] == nil || body["clientId"] != "app-id" {
		t.Fatalf("save = %d %v", status, body)
	}
	if strings.Contains(fmt.Sprint(body), "App-secret-value-1") {
		t.Error("the answer holds the secret")
	}
	if set.Get(provider.Microsoft) == nil {
		t.Error("the saved provider isn't in service")
	}
	_, body, _ = serveAs(t, h, adminID, jsonReq("POST", "/api/v1/admin/providers/microsoft/test", map[string]any{"clientId": "app-id"}))
	if body["ok"] != true || body["problem"] != nil {
		t.Errorf("test with the stored secret = %v", body)
	}
	for name, req := range map[string]*http.Request{
		"no client id": jsonReq("PUT", "/api/v1/admin/providers/microsoft", map[string]any{"secret": "x"}),
		"bad tenant":   jsonReq("PUT", "/api/v1/admin/providers/microsoft", map[string]any{"clientId": "app-id", "tenant": "a b"}),
	} {
		if status, body, _ := serveAs(t, h, adminID, req); status != 400 || body["error"] != "invalid_request" {
			t.Errorf("%s = %d %v", name, status, body)
		}
	}
	if status, _, _ := serveAs(t, h, adminID, jsonReq("PUT", "/api/v1/admin/providers/yahoo", map[string]any{"clientId": "x"})); status != 404 {
		t.Errorf("unknown provider = %d", status)
	}
	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/providers/microsoft", nil)); status != 204 {
		t.Errorf("delete = %d", status)
	}
	if set.Get(provider.Microsoft) != nil {
		t.Error("the removed provider is still in service")
	}
	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/providers/microsoft", nil)); status != 404 {
		t.Errorf("delete twice = %d", status)
	}
}
