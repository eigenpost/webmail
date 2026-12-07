package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/importer"
)

// fakeImports runs no copy: it keeps the requests it was given and answers
// with the jobs it holds.
type fakeImports struct {
	mu       sync.Mutex
	started  []importer.Request
	startErr error
	jobs     map[string]importer.Job
	stopped  []string
}

func (f *fakeImports) Start(_ context.Context, req importer.Request) (importer.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return importer.Job{}, f.startErr
	}
	req, err := importer.Normalize(req)
	if err != nil {
		return importer.Job{}, err
	}
	f.started = append(f.started, req)
	job := importer.Job{ID: "job-1", Domain: req.Domain, State: importer.JobRunning, StartedAt: time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)}
	for _, a := range req.Addresses() {
		job.Mailboxes = append(job.Mailboxes, importer.MailboxProgress{Address: a, State: importer.StateWaiting})
	}
	f.jobs = map[string]importer.Job{job.ID: job}
	return job, nil
}

func (f *fakeImports) Job(id string) (importer.Job, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[id]
	return j, ok
}

func (f *fakeImports) Jobs() []importer.Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []importer.Job{}
	for _, j := range f.jobs {
		out = append(out, j)
	}
	return out
}

func (f *fakeImports) Stop(_ context.Context, id string) (importer.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
	j := f.jobs[id]
	j.State = importer.JobStopped
	f.jobs[id] = j
	return j, nil
}

func (f *fakeImports) Probe(context.Context, importer.Source) (importer.Probe, error) {
	return importer.Probe{Server: importer.ServerUnknown}, nil
}

func importDo(t *testing.T, h http.Handler, userID, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if userID != "" {
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

const importBodyJSON = `{"source":{"host":"mail.example.org","port":993,"tls":"tls","sieve":{"host":"sieve.example.org","port":4190,"tls":"starttls"}},
	"login":{"kind":"master","user":"admin@example.org","password":"master-secret","form":"target%master","mailboxes":["alice@example.com","bob@example.com"]},
	"domain":"example.com","contacts":"https://mail.example.org/dav/card"}`

func TestImportRoutes(t *testing.T) {
	t.Parallel()
	runner := &fakeImports{}
	activity := &memActivity{}
	h := NewImportAdminHandlers(ImportAdmin{Auth: &mailAdminAuth{}, Runner: runner, Activity: activity})

	if code, _ := importDo(t, h, "user-2", http.MethodPost, "/api/v1/admin/import", importBodyJSON); code != http.StatusForbidden {
		t.Fatalf("not an administrator: %d", code)
	}

	code, body := importDo(t, h, adminID, http.MethodPost, "/api/v1/admin/import", importBodyJSON)
	if code != http.StatusAccepted {
		t.Fatalf("start: %d %s", code, body)
	}
	if strings.Contains(body, "master-secret") {
		t.Fatalf("the answer holds the password: %s", body)
	}
	var job map[string]any
	if err := json.Unmarshal([]byte(body), &job); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": "job-1", "domain": "example.com", "state": "running", "startedAt": "2026-12-01T20:00:00Z", "finishedAt": nil,
		"resetPasswords": []any{},
		"mailboxes": []any{
			map[string]any{"address": "alice@example.com", "state": "waiting", "folders": 0.0, "foldersDone": 0.0, "messages": 0.0,
				"copied": 0.0, "skipped": 0.0, "contacts": nil, "filters": nil, "filtersRefused": []any{}, "password": nil, "error": nil, "form": nil},
			map[string]any{"address": "bob@example.com", "state": "waiting", "folders": 0.0, "foldersDone": 0.0, "messages": 0.0,
				"copied": 0.0, "skipped": 0.0, "contacts": nil, "filters": nil, "filtersRefused": []any{}, "password": nil, "error": nil, "form": nil},
		},
	}
	if !reflect.DeepEqual(job, want) {
		t.Errorf("job = %v", job)
	}
	got := runner.started[0]
	if got.Login.Form != importer.FormPercent || got.Login.Password != "master-secret" || got.Contacts != "https://mail.example.org/dav/card" || got.Source.Port != 993 {
		t.Errorf("request = %v %+v", got, got.Source)
	}
	if s := got.Source.Sieve; s == nil || *s != (importer.Endpoint{Host: "sieve.example.org", Port: 4190, TLS: "starttls"}) {
		t.Errorf("source.sieve = %+v", s)
	}
	activity.expect(t, adminID+" import.start alice@example.com", adminID+" import.start bob@example.com")

	if code, body := importDo(t, h, adminID, http.MethodGet, "/api/v1/admin/import/job-1", ""); code != http.StatusOK || !strings.Contains(body, `"id":"job-1"`) {
		t.Errorf("get: %d %s", code, body)
	}
	if code, body := importDo(t, h, adminID, http.MethodGet, "/api/v1/admin/import", ""); code != http.StatusOK || !strings.HasPrefix(body, `[{"domain":"example.com"`) {
		t.Errorf("list: %d %s", code, body)
	}
	if code, _ := importDo(t, h, adminID, http.MethodGet, "/api/v1/admin/import/nope", ""); code != http.StatusNotFound {
		t.Errorf("unknown job: %d", code)
	}
	if code, _ := importDo(t, h, adminID, http.MethodDelete, "/api/v1/admin/import/job-1", ""); code != http.StatusNoContent {
		t.Errorf("stop: %d", code)
	}
	activity.expect(t, adminID+" import.start alice@example.com", adminID+" import.start bob@example.com",
		adminID+" import.stop alice@example.com", adminID+" import.stop bob@example.com")
	// Stopping a stopped job changes nothing and logs nothing more.
	if code, _ := importDo(t, h, adminID, http.MethodDelete, "/api/v1/admin/import/job-1", ""); code != http.StatusNoContent || len(activity.lines()) != 4 {
		t.Errorf("stop again: %d %v", code, activity.lines())
	}
	if code, _ := importDo(t, h, adminID, http.MethodDelete, "/api/v1/admin/import/nope", ""); code != http.StatusNotFound {
		t.Errorf("stop unknown: %d", code)
	}

	runner.startErr = importer.ErrRunning
	if code, body := importDo(t, h, adminID, http.MethodPost, "/api/v1/admin/import", importBodyJSON); code != http.StatusConflict || !strings.Contains(body, `"error":"import_running"`) {
		t.Errorf("while running: %d %s", code, body)
	}
}

func TestImportRoutes_Invalid(t *testing.T) {
	t.Parallel()
	h := NewImportAdminHandlers(ImportAdmin{Auth: &mailAdminAuth{}, Runner: &fakeImports{}})
	cases := []struct {
		body, field string
	}{
		{strings.Replace(importBodyJSON, `"tls":"tls"`, `"tls":"ssl"`, 1), "source.tls"},
		{strings.Replace(importBodyJSON, `"form":"target%master"`, `"form":"x"`, 1), "login.form"},
		{strings.Replace(importBodyJSON, `"bob@example.com"`, `"bob@example.org"`, 1), "login.mailboxes"},
		{`{"source":{"host":"mail.example.org","port":993,"tls":"tls"},"login":{"kind":"per_mailbox","passwords":{"alice@example.com":""}},"domain":"example.com"}`, "login.passwords"},
	}
	for _, c := range cases {
		code, body := importDo(t, h, adminID, http.MethodPost, "/api/v1/admin/import", c.body)
		if code != http.StatusBadRequest || !strings.Contains(body, `"field":"`+c.field+`"`) {
			t.Errorf("%s: %d %s", c.field, code, body)
		}
		if strings.Contains(body, "master-secret") {
			t.Errorf("%s: the answer holds the password", c.field)
		}
	}
	if code, body := importDo(t, h, adminID, http.MethodPost, "/api/v1/admin/import", `{"surprise":1}`); code != http.StatusBadRequest || !strings.Contains(body, "invalid_request") {
		t.Errorf("unknown field: %d %s", code, body)
	}
	large := `{"domain":"` + strings.Repeat("a", maxImportBodyBytes) + `"}`
	if code, _ := importDo(t, h, adminID, http.MethodPost, "/api/v1/admin/import", large); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", code)
	}
}

func TestImportRoutes_NoBundledServer(t *testing.T) {
	t.Parallel()
	h := NewImportAdminHandlers(ImportAdmin{Auth: &mailAdminAuth{}})
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		if code, _ := importDo(t, h, adminID, method, "/api/v1/admin/import", importBodyJSON); code != http.StatusNotFound {
			t.Errorf("%s: %d", method, code)
		}
	}
}
