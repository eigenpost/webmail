package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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

type memoryBrandRows struct {
	mu   sync.Mutex
	rows map[string]brand.Row
}

func (m *memoryBrandRows) ListBrands(context.Context) ([]brand.Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []brand.Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memoryBrandRows) PutBrand(_ context.Context, row brand.Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.Domain] = row
	return nil
}

func (m *memoryBrandRows) DeleteBrand(_ context.Context, domain string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[domain]
	delete(m.rows, domain)
	return ok, nil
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

// brandForm is a multipart PUT of a brand.
func brandForm(t *testing.T, domain string, fields map[string]string, logo []byte) *http.Request {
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
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/brands/"+domain, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

var adminPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

func TestBrandAdmin(t *testing.T) {
	store := brand.NewStore(mustParseConfig(t, ""))
	if err := store.Open(context.Background(), &memoryBrandRows{rows: map[string]brand.Row{}}); err != nil {
		t.Fatal(err)
	}
	h := NewBrandAdminHandlers(BrandAdmin{Auth: &mailAdminAuth{}, Brands: store, Brandable: func(d string) bool { return d == "example.net" }})

	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands/example.net", nil),
		brandForm(t, "example.net", map[string]string{"name": "Net Co"}, nil),
		httptest.NewRequest(http.MethodDelete, "/api/v1/admin/brands/example.net", nil),
	} {
		if status, body, _ := serveAs(t, h, "someone-else", req); status != http.StatusForbidden || body["error"] != "administrator_required" {
			t.Errorf("%s as a non-administrator = %d %v", req.Method, status, body)
		}
	}

	status, body, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands/example.net", nil))
	if status != 200 || body["source"] != "none" || body["logoUrl"] != nil || body["name"] != "" {
		t.Fatalf("before = %d %v", status, body)
	}
	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, "/api/v1/admin/brands/example.com", nil)); status != 404 {
		t.Errorf("a domain that can't be branded = %d", status)
	}

	status, body, _ = serveAs(t, h, adminID, brandForm(t, "example.net", map[string]string{"name": "Net Co", "accent": "#0A66C2", "radius": "0.5rem"}, adminPNG))
	if status != 200 || body["source"] != "dashboard" || body["name"] != "Net Co" || body["accent"] != "#0a66c2" || body["radius"] != "0.5rem" ||
		!strings.HasPrefix(fmt.Sprint(body["logoUrl"]), "/brand/logo/") {
		t.Fatalf("saved = %d %v", status, body)
	}
	logoURL := body["logoUrl"]
	if b := store.BrandForHost("mail.example.net"); b == nil || b.Name != "Net Co" {
		t.Error("the saved brand isn't served without a restart")
	}

	// Saving again without a logo keeps it; removeLogo drops it.
	_, body, _ = serveAs(t, h, adminID, brandForm(t, "example.net", map[string]string{"name": "Net Co 2"}, nil))
	if body["logoUrl"] != logoURL || body["accent"] != nil {
		t.Errorf("kept logo = %v", body)
	}
	_, body, _ = serveAs(t, h, adminID, brandForm(t, "example.net", map[string]string{"name": "Net Co 2", "removeLogo": "true"}, nil))
	if body["logoUrl"] != nil {
		t.Errorf("removed logo = %v", body)
	}

	for name, tc := range map[string]struct {
		fields map[string]string
		logo   []byte
		field  string
	}{
		"no name":      {map[string]string{}, nil, "name"},
		"long name":    {map[string]string{"name": strings.Repeat("x", 61)}, nil, "name"},
		"bad accent":   {map[string]string{"name": "x", "accent": "blue"}, nil, "accent"},
		"bad radius":   {map[string]string{"name": "x", "radius": "5px"}, nil, "radius"},
		"gif logo":     {map[string]string{"name": "x"}, []byte("GIF89a"), "logo"},
		"script logo":  {map[string]string{"name": "x"}, []byte(`<svg><script>alert(1)</script></svg>`), "logo"},
		"logo too big": {map[string]string{"name": "x"}, append(bytes.Repeat([]byte(" "), brand.MaxLogo), []byte("<svg/>")...), "logo"},
	} {
		status, body, _ := serveAs(t, h, adminID, brandForm(t, "example.net", tc.fields, tc.logo))
		if status != 400 || body["error"] != "invalid_request" || body["field"] != tc.field {
			t.Errorf("%s = %d %v", name, status, body)
		}
	}
	huge := brandForm(t, "example.net", map[string]string{"name": "x"}, bytes.Repeat([]byte("x"), maxBrandForm+1))
	if status, body, _ := serveAs(t, h, adminID, huge); status != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized form = %d %v", status, body)
	}

	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/brands/example.net", nil)); status != 204 {
		t.Errorf("delete = %d", status)
	}
	if status, _, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/brands/example.net", nil)); status != 404 {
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
