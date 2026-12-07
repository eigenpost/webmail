package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// fullDraftJSON is a draft request body exercising every DraftInput field.
func fullDraftJSON() string {
	return `{
		"from": "me@example.com",
		"to": ["to@example.com"],
		"cc": ["cc@example.com"],
		"bcc": ["hidden@example.com"],
		"subject": "Plan",
		"textBody": "plain body",
		"htmlBody": "<p>html body</p>",
		"attachments": [{"filename": "notes.txt", "mimeType": "text/plain", "contentBase64": "` +
		base64.StdEncoding.EncodeToString([]byte("attached notes")) + `"}]
	}`
}

func doDraftRequest(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return got
}

func TestSaveDraftHandler(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		body       string
		saveErr    error
		wantStatus int
		wantError  string
	}{
		{name: "full draft", body: fullDraftJSON(), wantStatus: http.StatusCreated},
		{name: "empty draft is valid", body: `{}`, wantStatus: http.StatusCreated},
		{name: "malformed json", body: `{`, wantStatus: http.StatusBadRequest, wantError: "invalid_request"},
		{name: "invalid attachment base64", body: `{"attachments":[{"filename":"a","contentBase64":"!!!"}]}`, wantStatus: http.StatusBadRequest, wantError: "invalid_request"},
		{name: "reauth", body: `{}`, saveErr: &imap.ErrReauthRequired{Err: errors.New("no")}, wantStatus: http.StatusConflict, wantError: "reauth_required"},
		{name: "uid unknown", body: `{}`, saveErr: &imap.ErrUIDUnknown{Folder: "Drafts"}, wantStatus: http.StatusBadGateway, wantError: "imap_unavailable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				SaveDraftFunc: func(raw []byte, messageID string) (string, uint32, error) {
					if tt.saveErr != nil {
						return "", 0, tt.saveErr
					}
					return "Drafts", 812, nil
				},
			}
			h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
			rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", tt.body)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			got := decodeBody(t, rec)
			if tt.wantError != "" {
				if got["error"] != tt.wantError {
					t.Fatalf("error = %v, want %q", got["error"], tt.wantError)
				}
				return
			}
			if got["uid"] != float64(812) || got["folder"] != "Drafts" {
				t.Fatalf("response = %v, want uid 812 in Drafts", got)
			}
			if _, present := got["previousRemoved"]; present {
				t.Fatal("POST response carries previousRemoved, want it only on PUT")
			}
		})
	}

	t.Run("stored draft carries Bcc", func(t *testing.T) {
		engine := &fakeEngine{SaveDraftFunc: func([]byte, string) (string, uint32, error) { return "Drafts", 1, nil }}
		h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
		doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", fullDraftJSON())
		if !bytes.Contains(engine.gotRaw, []byte("Bcc: <hidden@example.com>")) {
			t.Fatalf("raw draft missing Bcc header:\n%s", engine.gotRaw)
		}
	})

	t.Run("over the size cap is 413", func(t *testing.T) {
		engine := &fakeEngine{}
		h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
		huge := `{"textBody":"` + strings.Repeat("a", maxComposeRequestBytes) + `"}`
		rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", huge)
		if rec.Code != http.StatusRequestEntityTooLarge || decodeBody(t, rec)["error"] != "payload_too_large" {
			t.Fatalf("status = %d body %s, want 413 payload_too_large", rec.Code, rec.Body.String())
		}
	})
}

func TestReplaceDraftHandler(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		path        string
		oldRemoved  bool
		replaceErr  error
		wantStatus  int
		wantError   string
		wantRemoved bool
	}{
		{name: "replaced", path: "/api/v1/accounts/acct1/drafts/812", oldRemoved: true, wantStatus: http.StatusOK, wantRemoved: true},
		{name: "saved but old copy kept", path: "/api/v1/accounts/acct1/drafts/812", oldRemoved: false, wantStatus: http.StatusOK, wantRemoved: false},
		{name: "stale uid", path: "/api/v1/accounts/acct1/drafts/812", replaceErr: &imap.ErrDraftGone{UID: 812}, wantStatus: http.StatusConflict, wantError: "draft_gone"},
		{name: "non-numeric uid", path: "/api/v1/accounts/acct1/drafts/abc", wantStatus: http.StatusBadRequest, wantError: "bad_request"},
		{name: "zero uid", path: "/api/v1/accounts/acct1/drafts/0", wantStatus: http.StatusBadRequest, wantError: "bad_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				ReplaceDraftFunc: func(oldUID uint32, raw []byte, messageID string) (string, uint32, bool, error) {
					if tt.replaceErr != nil {
						return "", 0, false, tt.replaceErr
					}
					return "Drafts", 813, tt.oldRemoved, nil
				},
			}
			h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
			rec := doDraftRequest(t, h, http.MethodPut, tt.path, fullDraftJSON())

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			got := decodeBody(t, rec)
			if tt.wantError != "" {
				if got["error"] != tt.wantError {
					t.Fatalf("error = %v, want %q", got["error"], tt.wantError)
				}
				return
			}
			if engine.gotUID != 812 {
				t.Fatalf("ReplaceDraft oldUID = %d, want 812", engine.gotUID)
			}
			if got["uid"] != float64(813) || got["previousRemoved"] != tt.wantRemoved {
				t.Fatalf("response = %v, want uid 813, previousRemoved %v", got, tt.wantRemoved)
			}
		})
	}
}

// racingDraftEngine simulates ReplaceDraft's real check-append-remove
// sequence against shared state, with a pause between the check and the
// append, so concurrent replaces of one UID would duplicate the draft if
// the handler did not serialize them.
type racingDraftEngine struct {
	fakeEngine
	mu         sync.Mutex
	currentUID uint32
	appends    atomic.Int32
}

func (e *racingDraftEngine) ReplaceDraft(_ context.Context, oldUID uint32, _ []byte, _ string) (string, uint32, bool, error) {
	e.mu.Lock()
	current := e.currentUID
	e.mu.Unlock()
	if oldUID != current {
		return "", 0, false, &imap.ErrDraftGone{UID: oldUID}
	}

	time.Sleep(5 * time.Millisecond) // window between check and append

	e.appends.Add(1)
	e.mu.Lock()
	e.currentUID++
	newUID := e.currentUID
	e.mu.Unlock()
	return "Drafts", newUID, true, nil
}

func TestReplaceDraftHandler_ConcurrentReplacesOfOneUID(t *testing.T) {
	t.Parallel()
	for _, n := range []int{2, 10} {
		t.Run(fmt.Sprintf("%d concurrent", n), func(t *testing.T) {
			engine := &racingDraftEngine{currentUID: 812}
			h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())

			var ok, gone atomic.Int32
			var wg sync.WaitGroup
			for range n {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/812", `{"textBody":"x"}`)
					switch rec.Code {
					case http.StatusOK:
						ok.Add(1)
					case http.StatusConflict:
						gone.Add(1)
					default:
						t.Errorf("unexpected status %d: %s", rec.Code, rec.Body.String())
					}
				}()
			}
			wg.Wait()

			if ok.Load() != 1 || gone.Load() != int32(n-1) || engine.appends.Load() != 1 {
				t.Fatalf("ok=%d gone=%d appends=%d, want 1/%d/1", ok.Load(), gone.Load(), engine.appends.Load(), n-1)
			}
		})
	}
}

func TestDeleteDraftHandler(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		deleteErr  error
		wantStatus int
		wantError  string
	}{
		{name: "deleted", wantStatus: http.StatusNoContent},
		{name: "missing uid", deleteErr: &imap.ErrNotFound{Folder: "Drafts", UID: 812}, wantStatus: http.StatusNotFound, wantError: "not_found"},
		{name: "server lacks UIDPLUS", deleteErr: &imap.ErrUnsupported{Capability: "UIDPLUS"}, wantStatus: http.StatusNotFound, wantError: "unsupported_extension"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{DeleteDraftFunc: func(uint32) error { return tt.deleteErr }}
			h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
			rec := doDraftRequest(t, h, http.MethodDelete, "/api/v1/accounts/acct1/drafts/812", "")

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantError != "" && decodeBody(t, rec)["error"] != tt.wantError {
				t.Fatalf("error = %v, want %q", decodeBody(t, rec)["error"], tt.wantError)
			}
			if engine.gotUID != 812 {
				t.Fatalf("DeleteDraft uid = %d, want 812", engine.gotUID)
			}
		})
	}
}

// TestDraftRoundTrip: a draft
// saved through POST /drafts comes back through the existing whole-message
// body-part route with every field intact, Bcc included.
func TestDraftRoundTrip(t *testing.T) {
	t.Parallel()
	var stored []byte
	engine := &fakeEngine{
		SaveDraftFunc: func(raw []byte, _ string) (string, uint32, error) {
			stored = raw
			return "Drafts", 812, nil
		},
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(bytes.NewReader(stored)), imap.BodyPartMeta{MIMEType: "message/rfc822", Size: int64(len(stored))}, nil
		},
	}

	save := doDraftRequest(t, NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks()), http.MethodPost, "/api/v1/accounts/acct1/drafts", fullDraftJSON())
	if save.Code != http.StatusCreated {
		t.Fatalf("save status = %d: %s", save.Code, save.Body.String())
	}

	load := doDraftRequest(t, NewImapHandlers(fixedImapResolver(engine)), http.MethodGet, "/api/v1/accounts/acct1/folders/Drafts/messages/812/parts/", "")
	if load.Code != http.StatusOK {
		t.Fatalf("load status = %d: %s", load.Code, load.Body.String())
	}

	mr, err := mail.CreateReader(bytes.NewReader(load.Body.Bytes()))
	if err != nil {
		t.Fatalf("parse loaded draft: %v", err)
	}
	for field, want := range map[string]string{"From": "me@example.com", "To": "to@example.com", "Cc": "cc@example.com", "Bcc": "hidden@example.com"} {
		addrs, err := mr.Header.AddressList(field)
		if err != nil || len(addrs) != 1 || addrs[0].Address != want {
			t.Fatalf("%s = %v (err %v), want %s", field, addrs, err, want)
		}
	}
	if subject, _ := mr.Header.Subject(); subject != "Plan" {
		t.Fatalf("Subject = %q, want Plan", subject)
	}

	var text, html, attachment string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		body, _ := io.ReadAll(part.Body)
		switch h := part.Header.(type) {
		case *mail.InlineHeader:
			ct, _, _ := h.ContentType()
			if ct == "text/plain" {
				text = string(body)
			} else if ct == "text/html" {
				html = string(body)
			}
		case *mail.AttachmentHeader:
			if name, _ := h.Filename(); name == "notes.txt" {
				attachment = string(body)
			}
		}
	}
	if text != "plain body" || html != "<p>html body</p>" || attachment != "attached notes" {
		t.Fatalf("bodies = %q / %q / attachment %q, want all fields intact", text, html, attachment)
	}
}

// TestSaveDraftHandler_ComposedOverCap: a request under the body cap whose
// composed message is over the message cap is 413 payload_too_large, not
// 400, and nothing is saved (fakeEngine panics on SaveDraft). The message
// cap is lowered to 4 KiB so this runs on a few KiB, not 35 MiB.
func TestSaveDraftHandler_ComposedOverCap(t *testing.T) {
	// Not parallel: the lowered cap is process-wide.
	defer smtp.SetMaxMessageBytesForTest(4 << 10)()
	content := base64.StdEncoding.EncodeToString(make([]byte, 8<<10))
	body := `{"textBody":"x","attachments":[{"filename":"a.bin","mimeType":"application/octet-stream","contentBase64":"` + content + `"}]}`
	if len(body) >= maxComposeRequestBytes {
		t.Fatalf("request is %d bytes, want it under the %d cap", len(body), maxComposeRequestBytes)
	}
	h := NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())

	rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body %.200s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec); got["error"] != "payload_too_large" {
		t.Fatalf("error = %v, want payload_too_large", got["error"])
	}
}
