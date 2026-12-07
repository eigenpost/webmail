package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// fakeManager is a test double implementing sieve.Manager. Each *Func field,
// when non-nil, backs the corresponding method; calling a method whose Func
// is unset panics, surfacing accidental/unexpected invocations (mirrors
// smtp_handlers_test.go's fakeSender).
type fakeManager struct {
	ListScriptsFunc  func(cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error)
	GetScriptFunc    func(cfg sieve.SieveConfig, name string) (sieve.SieveScript, error)
	PutScriptFunc    func(cfg sieve.SieveConfig, name string, content string) error
	DeleteScriptFunc func(cfg sieve.SieveConfig, name string) error
	SetActiveFunc    func(cfg sieve.SieveConfig, name string) error
	CapabilitiesFunc func(cfg sieve.SieveConfig) (map[string]bool, error)

	gotName    string
	gotContent string
}

func (f *fakeManager) ListScripts(ctx context.Context, cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
	if f.ListScriptsFunc != nil {
		return f.ListScriptsFunc(cfg)
	}
	panic("fakeManager: ListScriptsFunc not set")
}

func (f *fakeManager) GetScript(ctx context.Context, cfg sieve.SieveConfig, name string) (sieve.SieveScript, error) {
	f.gotName = name
	if f.GetScriptFunc != nil {
		return f.GetScriptFunc(cfg, name)
	}
	panic("fakeManager: GetScriptFunc not set")
}

func (f *fakeManager) PutScript(ctx context.Context, cfg sieve.SieveConfig, name string, content string) error {
	f.gotName = name
	f.gotContent = content
	if f.PutScriptFunc != nil {
		return f.PutScriptFunc(cfg, name, content)
	}
	panic("fakeManager: PutScriptFunc not set")
}

func (f *fakeManager) DeleteScript(ctx context.Context, cfg sieve.SieveConfig, name string) error {
	f.gotName = name
	if f.DeleteScriptFunc != nil {
		return f.DeleteScriptFunc(cfg, name)
	}
	panic("fakeManager: DeleteScriptFunc not set")
}

func (f *fakeManager) SetActive(ctx context.Context, cfg sieve.SieveConfig, name string) error {
	f.gotName = name
	if f.SetActiveFunc != nil {
		return f.SetActiveFunc(cfg, name)
	}
	panic("fakeManager: SetActiveFunc not set")
}

func (f *fakeManager) Capabilities(ctx context.Context, cfg sieve.SieveConfig) (map[string]bool, error) {
	if f.CapabilitiesFunc != nil {
		return f.CapabilitiesFunc(cfg)
	}
	panic("fakeManager: CapabilitiesFunc not set")
}

// noActiveScript is a ListScriptsFunc for PUT and activate, which read the
// active script first to keep the auto-reply block.
func noActiveScript(sieve.SieveConfig) ([]sieve.ScriptSummary, error) { return nil, nil }

var testAccountSieveConfig = sieve.SieveConfig{
	AccountID: "acct1",
	Host:      "sieve.example.com",
	Port:      4190,
	TLSMode:   imap.TLSModeNone,
}

// fixedSieveConfigResolver always resolves to the same sieve.SieveConfig,
// regardless of accountID, standing in for G021's real per-account resolver
// at this handler-test layer.
func fixedSieveConfigResolver(cfg sieve.SieveConfig) SieveConfigResolver {
	return func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		return cfg, nil
	}
}

// notConfiguredResolver simulates an account that has no Sieve settings.
func notConfiguredResolver(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
	return sieve.SieveConfig{}, config.ErrSieveNotConfigured
}

type sieveErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func doSieveRequest(t *testing.T, handler http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var reqBody *bytes.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reqBody)
	if body != nil {
		req.Header.Set("Content-Type", "application/sieve")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestListScripts_OK(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		ListScriptsFunc: func(cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
			return []sieve.ScriptSummary{
				{Name: "my-filters", Active: true},
				{Name: "draft", Active: false},
			}, nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got struct {
		Scripts []scriptSummaryResponse `json:"scripts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Scripts) != 2 {
		t.Fatalf("scripts = %+v, want 2 entries", got.Scripts)
	}
	if got.Scripts[0].Name != "my-filters" || !got.Scripts[0].Active {
		t.Errorf("scripts[0] = %+v, want {my-filters true}", got.Scripts[0])
	}
}

func TestGetScript_OK(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		GetScriptFunc: func(cfg sieve.SieveConfig, name string) (sieve.SieveScript, error) {
			return sieve.SieveScript{Name: name, Content: "require [\"fileinto\"];\n", Active: true}, nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts/my-filters", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got scriptResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if got.Name != "my-filters" || got.Content != "require [\"fileinto\"];\n" || !got.Active {
		t.Errorf("got = %+v, want {my-filters require...; true}", got)
	}
	if manager.gotName != "my-filters" {
		t.Errorf("Manager.GetScript got name = %q, want %q", manager.gotName, "my-filters")
	}
}

func TestGetScript_NotFound(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		GetScriptFunc: func(cfg sieve.SieveConfig, name string) (sieve.SieveScript, error) {
			return sieve.SieveScript{}, &sieve.ScriptRejected{Name: name, Reason: "no such script"}
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts/missing", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	var body sieveErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestPutScript_NoContent(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		ListScriptsFunc: noActiveScript,
		PutScriptFunc: func(cfg sieve.SieveConfig, name string, content string) error {
			return nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	const content = "require [\"fileinto\"];\nif true { fileinto \"Junk\"; }\n"
	rec := doSieveRequest(t, handler, http.MethodPut, "/api/v1/accounts/acct1/sieve/scripts/my-filters", []byte(content))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if manager.gotName != "my-filters" {
		t.Errorf("Manager.PutScript got name = %q, want %q", manager.gotName, "my-filters")
	}
	if manager.gotContent != content {
		t.Errorf("Manager.PutScript got content = %q, want %q", manager.gotContent, content)
	}
}

func TestPutScript_ScriptRejected(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		ListScriptsFunc: noActiveScript,
		PutScriptFunc: func(cfg sieve.SieveConfig, name string, content string) error {
			return &sieve.ScriptRejected{Name: name, Reason: "line 3: syntax error"}
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodPut, "/api/v1/accounts/acct1/sieve/scripts/bad-script", []byte("garbage"))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	var body sieveErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "script_rejected" {
		t.Errorf("error code = %q, want %q", body.Error, "script_rejected")
	}
}

func TestDeleteScript_NoContent(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		DeleteScriptFunc: func(cfg sieve.SieveConfig, name string) error {
			return nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodDelete, "/api/v1/accounts/acct1/sieve/scripts/draft", nil)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if manager.gotName != "draft" {
		t.Errorf("Manager.DeleteScript got name = %q, want %q", manager.gotName, "draft")
	}
}

func TestDeleteScript_ActiveScriptRejected(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		DeleteScriptFunc: func(cfg sieve.SieveConfig, name string) error {
			return &sieve.ScriptRejected{Name: name, Reason: "cannot delete the active script"}
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodDelete, "/api/v1/accounts/acct1/sieve/scripts/my-filters", nil)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	var body sieveErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "script_rejected" {
		t.Errorf("error code = %q, want %q", body.Error, "script_rejected")
	}
}

func TestActivateScript_NoContent(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		ListScriptsFunc: noActiveScript,
		SetActiveFunc: func(cfg sieve.SieveConfig, name string) error {
			return nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodPost, "/api/v1/accounts/acct1/sieve/scripts/draft/activate", nil)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if manager.gotName != "draft" {
		t.Errorf("Manager.SetActive got name = %q, want %q", manager.gotName, "draft")
	}
}

// TestActivateScript_Deactivate proves the reserved "-" name maps to
// SETACTIVE "" (deactivate-all), per
// docs/api/filters-and-auto-reply.md#activate-a-script.
func TestActivateScript_Deactivate(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		SetActiveFunc: func(cfg sieve.SieveConfig, name string) error {
			return nil
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodPost, "/api/v1/accounts/acct1/sieve/scripts/-/activate", nil)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if manager.gotName != "" {
		t.Errorf("Manager.SetActive got name = %q, want empty string for deactivate-all", manager.gotName)
	}
}

func TestActivateScript_Rejected(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{
		ListScriptsFunc: noActiveScript,
		SetActiveFunc: func(cfg sieve.SieveConfig, name string) error {
			return &sieve.ScriptRejected{Name: name, Reason: "internal error"}
		},
	}
	handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

	rec := doSieveRequest(t, handler, http.MethodPost, "/api/v1/accounts/acct1/sieve/scripts/draft/activate", nil)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}
}

// TestSieveEndpoints_NotConfigured proves every endpoint maps a
// config.ErrSieveNotConfigured resolveConfig result to 404
// sieve_not_configured before any Manager call is attempted (the fakeManager
// has no *Func fields set, so a call would panic if reached).
func TestSieveEndpoints_NotConfigured(t *testing.T) {
	t.Parallel()
	manager := &fakeManager{}
	handler := NewSieveHandlers(manager, notConfiguredResolver)

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{"list", http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts"},
		{"get", http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts/my-filters"},
		{"put", http.MethodPut, "/api/v1/accounts/acct1/sieve/scripts/my-filters"},
		{"delete", http.MethodDelete, "/api/v1/accounts/acct1/sieve/scripts/my-filters"},
		{"activate", http.MethodPost, "/api/v1/accounts/acct1/sieve/scripts/my-filters/activate"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body []byte
			if tt.method == http.MethodPut {
				body = []byte("require [\"fileinto\"];")
			}
			rec := doSieveRequest(t, handler, tt.method, tt.path, body)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
			}

			var respBody sieveErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if respBody.Error != "sieve_not_configured" {
				t.Errorf("error code = %q, want %q", respBody.Error, "sieve_not_configured")
			}
		})
	}
}

// TestSieveEndpoints_ErrorMapping covers the Manager error -> HTTP
// status/error-code mapping shared across the write endpoints (PUT here
// stands in for DELETE/activate too, since they share writeSieveError).
func TestSieveEndpoints_ErrorMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "ErrUnavailable maps to 502 imap_unavailable",
			err:        &sieve.ErrUnavailable{Err: errNewForTest("dial tcp: connection refused")},
			wantStatus: http.StatusBadGateway,
			wantCode:   "imap_unavailable",
		},
		{
			name:       "ErrReauthRequired maps to 409 reauth_required",
			err:        &sieve.ErrReauthRequired{Err: errNewForTest("authentication failed")},
			wantStatus: http.StatusConflict,
			wantCode:   "reauth_required",
		},
		{
			name:       "ErrUnsupported maps to 404 unsupported_extension",
			err:        &sieve.ErrUnsupported{Capability: "ManageSieve"},
			wantStatus: http.StatusNotFound,
			wantCode:   "unsupported_extension",
		},
		{
			name:       "ScriptRejected with NONEXISTENT maps to 404 not_found",
			err:        &sieve.ScriptRejected{Name: "my-filters", Reason: "no such script", Code: "NONEXISTENT"},
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "other ScriptRejected maps to 422 script_rejected",
			err:        &sieve.ScriptRejected{Name: "my-filters", Reason: "syntax error"},
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "script_rejected",
		},
		{
			name:       "unclassified error maps to 500 internal_error",
			err:        errNewForTest("sieve: connect: unknown TLS mode \"bogus\""),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := &fakeManager{
				ListScriptsFunc: noActiveScript,
				PutScriptFunc: func(cfg sieve.SieveConfig, name string, content string) error {
					return tt.err
				},
			}
			handler := NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig))

			rec := doSieveRequest(t, handler, http.MethodPut, "/api/v1/accounts/acct1/sieve/scripts/my-filters", []byte("require [\"fileinto\"];"))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}

			var body sieveErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error code = %q, want %q", body.Error, tt.wantCode)
			}
		})
	}
}
