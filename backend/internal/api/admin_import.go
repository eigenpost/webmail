package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/importer"
)

// maxImportBodyBytes caps an import request: a thousand mailboxes with their
// passwords pass well within it.
const maxImportBodyBytes = 1 << 20

// ImportRunner runs imports in the background; *importer.Runner is one.
type ImportRunner interface {
	Start(ctx context.Context, req importer.Request) (importer.Job, error)
	Job(id string) (importer.Job, bool)
	Jobs() []importer.Job
	Stop(ctx context.Context, id string) (importer.Job, error)
	// Probe looks at a source without signing in (importer.ErrUnreachable
	// when its IMAP can't be reached).
	Probe(ctx context.Context, src importer.Source) (importer.Probe, error)
}

// ImportAdmin is what the import routes act on.
type ImportAdmin struct {
	Auth AdminCheck
	// Runner is nil without a bundled mail server: the routes then answer 404.
	Runner   ImportRunner
	Activity ActivityLog
}

// ImportAdminRoutes are the patterns NewImportAdminHandlers serves.
var ImportAdminRoutes = []string{
	"POST /api/v1/admin/import",
	"POST /api/v1/admin/import/probe",
	"GET /api/v1/admin/import",
	"GET /api/v1/admin/import/{id}",
	"DELETE /api/v1/admin/import/{id}",
}

// NewImportAdminHandlers serves moving mailboxes in from another IMAP server
// (docs/api/moving-in.md), for administrators.
func NewImportAdminHandlers(d ImportAdmin) http.Handler {
	h := &importHandlers{ImportAdmin: d}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/admin/import", adminOnly(d.Auth, h.withRunner(h.start)))
	mux.Handle("POST /api/v1/admin/import/probe", adminOnly(d.Auth, h.withRunner(h.probe)))
	mux.Handle("GET /api/v1/admin/import", adminOnly(d.Auth, h.withRunner(h.list)))
	mux.Handle("GET /api/v1/admin/import/{id}", adminOnly(d.Auth, h.withRunner(h.get)))
	mux.Handle("DELETE /api/v1/admin/import/{id}", adminOnly(d.Auth, h.withRunner(h.stop)))
	return mux
}

type importHandlers struct {
	ImportAdmin
}

func (h *importHandlers) withRunner(fn adminHandlerFunc) adminHandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, adminID string) {
		if h.Runner == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no bundled mail server"})
			return
		}
		fn(w, r, adminID)
	}
}

type importBody struct {
	Source struct {
		Host  string `json:"host"`
		Port  int    `json:"port"`
		TLS   string `json:"tls"`
		Sieve *struct {
			Host string `json:"host"`
			Port int    `json:"port"`
			TLS  string `json:"tls"`
		} `json:"sieve"`
	} `json:"source"`
	Login struct {
		Kind      string            `json:"kind"`
		User      string            `json:"user"`
		Password  string            `json:"password"`
		Form      string            `json:"form"`
		Mailboxes []string          `json:"mailboxes"`
		Passwords map[string]string `json:"passwords"`
	} `json:"login"`
	Domain   string `json:"domain"`
	Contacts string `json:"contacts"`
}

func (h *importHandlers) start(w http.ResponseWriter, r *http.Request, adminID string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var body importBody
	if err := dec.Decode(&body); err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxImportBodyBytes)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "malformed JSON request body"})
		return
	}
	source := importer.Source{Host: body.Source.Host, Port: body.Source.Port, TLS: body.Source.TLS}
	if s := body.Source.Sieve; s != nil {
		source.Sieve = &importer.Endpoint{Host: s.Host, Port: s.Port, TLS: s.TLS}
	}
	job, err := h.Runner.Start(r.Context(), importer.Request{
		Source: source,
		Login: importer.Login{
			Kind: body.Login.Kind, User: body.Login.User, Password: body.Login.Password, Form: body.Login.Form,
			Mailboxes: body.Login.Mailboxes, Passwords: body.Login.Passwords,
		},
		Domain:   body.Domain,
		Contacts: body.Contacts,
	})
	var field *importer.FieldError
	switch {
	case errors.As(err, &field):
		writeInvalid(w, field.Field, field.Message)
		return
	case errors.Is(err, importer.ErrRunning):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "import_running", "message": "An import is running."})
		return
	case err != nil && importer.Code(err) == importer.ErrBundled:
		writeMailAdminError(w, r, err)
		return
	case err != nil:
		writeInternalError(w, r, err)
		return
	}
	for _, m := range job.Mailboxes {
		audit(r, h.Activity, adminID, "import.start", m.Address, "job", job.ID)
	}
	writeJSON(w, http.StatusAccepted, importJobJSON(job))
}

// probe answers what the source shows without signing in, for the admin app
// to fill in the import's form.
func (h *importHandlers) probe(w http.ResponseWriter, r *http.Request, _ string) {
	var body struct {
		Source struct {
			Host string `json:"host"`
			Port int    `json:"port"`
			TLS  string `json:"tls"`
		} `json:"source"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	found, err := h.Runner.Probe(r.Context(), importer.Source{Host: body.Source.Host, Port: body.Source.Port, TLS: body.Source.TLS})
	var field *importer.FieldError
	switch {
	case errors.As(err, &field):
		writeInvalid(w, field.Field, field.Message)
		return
	case errors.Is(err, importer.ErrUnreachable):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "source_unreachable", "message": "The server couldn't be reached."})
		return
	case err != nil:
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": found.Server, "sieve": found.Sieve, "contacts": nullable(found.Contacts)})
}

func (h *importHandlers) list(w http.ResponseWriter, _ *http.Request, _ string) {
	jobs := h.Runner.Jobs()
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, importJobJSON(j))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *importHandlers) get(w http.ResponseWriter, r *http.Request, _ string) {
	job, ok := h.Runner.Job(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Not found"})
		return
	}
	writeJSON(w, http.StatusOK, importJobJSON(job))
}

func (h *importHandlers) stop(w http.ResponseWriter, r *http.Request, adminID string) {
	before, ok := h.Runner.Job(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Not found"})
		return
	}
	if _, err := h.Runner.Stop(r.Context(), before.ID); err != nil {
		writeInternalError(w, r, err)
		return
	}
	if before.State == importer.JobRunning {
		for _, m := range before.Mailboxes {
			if m.State == importer.StateWaiting || m.State == importer.StateCopying {
				audit(r, h.Activity, adminID, "import.stop", m.Address, "job", before.ID)
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func importJobJSON(j importer.Job) map[string]any {
	mailboxes := make([]map[string]any, 0, len(j.Mailboxes))
	for _, m := range j.Mailboxes {
		mailboxes = append(mailboxes, map[string]any{
			"address": m.Address, "state": m.State, "folders": m.Folders, "foldersDone": m.FoldersDone,
			"messages": m.Messages, "copied": m.Copied, "skipped": m.Skipped,
			"contacts": m.Contacts, "filters": m.Filters, "filtersRefused": nonNil(m.FiltersRefused),
			"password": nullable(m.Password), "error": nullable(m.Error), "form": nullable(m.Form),
		})
	}
	var finished any
	if j.FinishedAt != nil {
		finished = j.FinishedAt.UTC().Format(time.RFC3339)
	}
	reset := j.ResetPasswords
	if reset == nil {
		reset = []string{}
	}
	return map[string]any{
		"id": j.ID, "domain": j.Domain, "state": j.State,
		"startedAt": j.StartedAt.UTC().Format(time.RFC3339), "finishedAt": finished,
		"mailboxes": mailboxes, "resetPasswords": reset,
	}
}

// nullable is s, or JSON null when it is empty.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
