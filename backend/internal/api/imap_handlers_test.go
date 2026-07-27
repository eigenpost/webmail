package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// This file assumes T021 exposes the REST handlers for User Story 1 via:
//
//	func NewImapHandlers(resolve ImapResolver) http.Handler
//
// returning a single http.Handler (expected to be built on an http.ServeMux
// using Go 1.22+ method+wildcard patterns) that serves all three routes from
// contracts/rest-api.md:
//
//	GET /api/v1/accounts/{accountID}/folders
//	GET /api/v1/accounts/{accountID}/folders/{folder}/messages
//	GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}
//
// Per-account Engine resolution (accountID -> live Session/Engine) is a
// real, per-request concern wired in cmd/server/main.go (tasks.md T022); at
// this handler-test layer, fixedImapResolver wraps a single fakeEngine so
// existing tests can ignore accountID entirely, while
// TestImapResolverError_MapsThroughWriteImapError exercises the resolver's
// own error path.

// fixedImapResolver returns an ImapResolver that always resolves to engine,
// regardless of accountID -- the account-ownership/ID-to-Engine mapping
// itself is cmd/server/main.go's concern (T022), not this handler layer's.
func fixedImapResolver(engine imap.Engine) ImapResolver {
	return func(ctx context.Context, accountID string) (imap.Engine, error) {
		return engine, nil
	}
}

// fakeEngine is a test double implementing imap.Engine. Each *Func field,
// when non-nil, backs the corresponding method; calling a method whose Func
// is unset panics, surfacing accidental/unexpected invocations.
type fakeEngine struct {
	ConnectFunc       func(cfg imap.SessionConfig) error
	CloseFunc         func() error
	ListFoldersFunc   func() ([]imap.Folder, error)
	ListMessagesFunc  func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error)
	FetchBodyPartFunc func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error)
	CapabilitiesFunc  func() (map[string]bool, error)

	// gotWindow/gotFolder/gotUID/gotPartPath record the arguments passed on
	// the most recent corresponding call, so tests can assert
	// request -> Engine-call argument mapping.
	gotWindow   imap.FetchWindow
	gotFolder   string
	gotUID      uint32
	gotPartPath string
}

func (f *fakeEngine) Connect(ctx context.Context, cfg imap.SessionConfig) error {
	if f.ConnectFunc != nil {
		return f.ConnectFunc(cfg)
	}
	return nil
}

func (f *fakeEngine) Close(ctx context.Context) error {
	if f.CloseFunc != nil {
		return f.CloseFunc()
	}
	return nil
}

func (f *fakeEngine) ListFolders(ctx context.Context) ([]imap.Folder, error) {
	if f.ListFoldersFunc != nil {
		return f.ListFoldersFunc()
	}
	panic("fakeEngine: ListFoldersFunc not set")
}

func (f *fakeEngine) ListMessages(ctx context.Context, folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
	f.gotFolder = folder
	f.gotWindow = window
	if f.ListMessagesFunc != nil {
		return f.ListMessagesFunc(folder, window)
	}
	panic("fakeEngine: ListMessagesFunc not set")
}

func (f *fakeEngine) FetchBodyPart(ctx context.Context, folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
	f.gotFolder = folder
	f.gotUID = uid
	f.gotPartPath = partPath
	if f.FetchBodyPartFunc != nil {
		return f.FetchBodyPartFunc(folder, uid, partPath)
	}
	panic("fakeEngine: FetchBodyPartFunc not set")
}

func (f *fakeEngine) Capabilities(ctx context.Context) (map[string]bool, error) {
	if f.CapabilitiesFunc != nil {
		return f.CapabilitiesFunc()
	}
	panic("fakeEngine: CapabilitiesFunc not set")
}

// errMailboxNotFound simulates a generic (non-sentinel) error surfaced by the
// Engine layer for a nonexistent mailbox, e.g. wrapping a raw \Noselect/NO
// IMAP response. None of imap.ErrUnavailable / ErrReauthRequired /
// ErrUnsupported obviously represents "not found" (see report ambiguity
// note); this test exercises the handler's fallback mapping of an
// unrecognized error to 404 "not_found".
var errMailboxNotFound = errors.New("imap: NO [NONEXISTENT] mailbox does not exist")

// apiErrorBody mirrors the shared error body shape from contracts/rest-api.md.
type apiErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func TestListFolders_OK(t *testing.T) {
	engine := &fakeEngine{
		ListFoldersFunc: func() ([]imap.Folder, error) {
			return []imap.Folder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 12345,
					Exists:      42,
					Unseen:      3,
				},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json prefix", ct)
	}

	var got struct {
		Folders []struct {
			Name        string   `json:"name"`
			Delimiter   string   `json:"delimiter"`
			Attributes  []string `json:"attributes"`
			UIDValidity uint32   `json:"uidValidity"`
			Exists      uint32   `json:"exists"`
			Unseen      uint32   `json:"unseen"`
		} `json:"folders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Folders) != 1 {
		t.Fatalf("len(folders) = %d, want 1", len(got.Folders))
	}
	f := got.Folders[0]
	if f.Name != "INBOX" || f.Delimiter != "/" || f.UIDValidity != 12345 || f.Exists != 42 || f.Unseen != 3 {
		t.Errorf("folder = %+v, want name=INBOX delimiter=/ uidValidity=12345 exists=42 unseen=3", f)
	}
	if len(f.Attributes) != 1 || f.Attributes[0] != `\HasNoChildren` {
		t.Errorf("attributes = %v, want [\\HasNoChildren]", f.Attributes)
	}
}

func TestListMessages_OK_WindowMapping(t *testing.T) {
	sampleDate := time.Date(2026, 7, 24, 10, 0, 0, 0, time.UTC)
	engine := &fakeEngine{
		ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
			return []imap.MessageSummary{
				{
					UID: 991,
					Envelope: imap.Envelope{
						From:    []string{"a@example.com"},
						To:      []string{"b@example.com"},
						Subject: "Hi",
						Date:    sampleDate,
					},
					Flags: []string{`\Seen`},
					Size:  4096,
				},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages?limit=20&before=100", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.ListMessages folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotWindow.Limit != 20 {
		t.Errorf("FetchWindow.Limit = %d, want 20", engine.gotWindow.Limit)
	}
	if engine.gotWindow.Before != 100 {
		t.Errorf("FetchWindow.Before = %d, want 100", engine.gotWindow.Before)
	}

	var got struct {
		Messages []struct {
			UID      uint32 `json:"uid"`
			Envelope struct {
				From    []string `json:"from"`
				To      []string `json:"to"`
				Subject string   `json:"subject"`
				Date    string   `json:"date"`
			} `json:"envelope"`
			Flags []string `json:"flags"`
			Size  uint32   `json:"size"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Messages) != 1 {
		t.Fatalf("len(messages) = %d, want 1", len(got.Messages))
	}
	m := got.Messages[0]
	if m.UID != 991 || m.Size != 4096 {
		t.Errorf("message = %+v, want uid=991 size=4096", m)
	}
	if m.Envelope.Subject != "Hi" || len(m.Envelope.From) != 1 || m.Envelope.From[0] != "a@example.com" {
		t.Errorf("envelope = %+v", m.Envelope)
	}
	if len(m.Flags) != 1 || m.Flags[0] != `\Seen` {
		t.Errorf("flags = %v, want [\\Seen]", m.Flags)
	}
}

func TestFetchBodyPart_OK_Streaming(t *testing.T) {
	const partBody = "hello part bytes"

	engine := &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(partBody)), imap.BodyPartMeta{
				MIMEType: "text/plain",
				Encoding: "7bit",
				Size:     int64(len(partBody)),
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/991/parts/1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/plain")
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(partBody)) {
		t.Errorf("Content-Length = %q, want %q", cl, strconv.Itoa(len(partBody)))
	}
	if got := rec.Body.String(); got != partBody {
		t.Errorf("body = %q, want %q", got, partBody)
	}

	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.FetchBodyPart folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.FetchBodyPart uid = %d, want 991", engine.gotUID)
	}
	if engine.gotPartPath != "1" {
		t.Errorf("Engine.FetchBodyPart partPath = %q, want %q", engine.gotPartPath, "1")
	}
}

func TestFetchBodyPart_OK_UnknownSizeOmitsContentLength(t *testing.T) {
	const partBody = "streamed without a known size"

	engine := &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(partBody)), imap.BodyPartMeta{
				MIMEType: "application/octet-stream",
				Size:     -1,
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/991/parts/2", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" {
		t.Errorf("Content-Length = %q, want empty (unknown size, chunked)", cl)
	}
	if got := rec.Body.String(); got != partBody {
		t.Errorf("body = %q, want %q", got, partBody)
	}
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "ErrUnavailable maps to 502 imap_unavailable",
			err:        &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")},
			wantStatus: http.StatusBadGateway,
			wantCode:   "imap_unavailable",
		},
		{
			name:       "ErrReauthRequired maps to 401 reauth_required",
			err:        &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED] invalid credentials")},
			wantStatus: http.StatusUnauthorized,
			wantCode:   "reauth_required",
		},
		{
			name:       "ErrUnsupported maps to 404 unsupported_extension",
			err:        &imap.ErrUnsupported{Capability: "CONDSTORE"},
			wantStatus: http.StatusNotFound,
			wantCode:   "unsupported_extension",
		},
		{
			name:       "unrecognized/generic error (nonexistent mailbox) maps to 404 not_found",
			err:        errMailboxNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				ListFoldersFunc: func() ([]imap.Folder, error) {
					return nil, tt.err
				},
			}
			handler := NewImapHandlers(fixedImapResolver(engine))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}

			var body apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error code = %q, want %q", body.Error, tt.wantCode)
			}
			if body.Message == "" {
				t.Errorf("message = %q, want non-empty human-readable detail", body.Message)
			}
		})
	}
}

func TestErrorMapping_NotFoundOnMessagesEndpoint(t *testing.T) {
	// contracts/rest-api.md: "plus 404 Not Found if folder doesn't exist" on
	// the ListMessages endpoint specifically.
	engine := &fakeEngine{
		ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
			return nil, errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/NoSuchFolder/messages", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestImapResolverError_MapsThroughWriteImapError(t *testing.T) {
	// A resolver failure (e.g. account ownership/decryption/connect
	// failure in cmd/server/main.go's real resolver, tasks.md T022) must be
	// mapped through the same writeImapError taxonomy as an Engine-level
	// failure, since ImapResolver's error is surfaced before any Engine
	// method is even called.
	resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
		return nil, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
	}
	handler := NewImapHandlers(resolve)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "imap_unavailable" {
		t.Errorf("error code = %q, want %q", body.Error, "imap_unavailable")
	}
}
