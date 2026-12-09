package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// AutoReplyManager is what the auto-reply routes need from ManageSieve: the
// script operations and the server's Sieve extensions. *sieve.Pool and
// *sieve.Client implement it.
type AutoReplyManager interface {
	sieve.Manager
	Extensions(ctx context.Context, cfg sieve.SieveConfig) (sieve.Extensions, error)
}

// UserReader reads the stored User; auth.Service implements it. The
// auto-reply's :from is the primary account's sign-in address, which the
// access token doesn't carry.
type UserReader interface {
	GetUser(ctx context.Context, userID string) (auth.User, error)
}

// AutoReplyOption configures NewAutoReplyHandlers.
type AutoReplyOption func(*autoReplyHandlers)

// WithAutoReplyClock sets the clock `ended` and `scheduled` are read
// against (time.Now by default).
func WithAutoReplyClock(now func() time.Time) AutoReplyOption {
	return func(h *autoReplyHandlers) { h.now = now }
}

type autoReplyHandlers struct {
	manager AutoReplyManager
	resolve SieveConfigResolver
	users   UserReader
	now     func() time.Time
}

// NewAutoReplyHandlers serves GET and PUT
// /api/v1/accounts/{accountID}/auto-reply. The auto-reply is a block Eigenpost
// owns in the account's active Sieve script, so the rest of the script is
// left as the user or another client wrote it.
func NewAutoReplyHandlers(manager AutoReplyManager, resolve SieveConfigResolver, users UserReader, opts ...AutoReplyOption) http.Handler {
	h := &autoReplyHandlers{manager: manager, resolve: resolve, users: users, now: time.Now}
	for _, o := range opts {
		o(h)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/auto-reply", h.get)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/auto-reply", h.put)
	return mux
}

// The auto-reply's limits.
const (
	autoReplyMaxSubject  = 200
	autoReplyMaxBody     = 4000
	autoReplyMinDays     = 1
	autoReplyMaxDays     = 30
	autoReplyDefaultDays = 7
)

// autoReplyResponse is the GET shape when the account can have an
// auto-reply; otherwise the body is only {"available": false}.
type autoReplyResponse struct {
	Available bool   `json:"available"`
	Dates     bool   `json:"dates"`
	On        bool   `json:"on"`
	Ended     bool   `json:"ended"`
	Scheduled bool   `json:"scheduled"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	Days      int    `json:"days"`
}

var unavailableAutoReply = map[string]any{"available": false}

func (h *autoReplyHandlers) get(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.resolve(r.Context(), r.PathValue("accountID"))
	if errors.Is(err, config.ErrSieveNotConfigured) {
		writeJSON(w, http.StatusOK, unavailableAutoReply)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	ext, err := h.manager.Extensions(r.Context(), cfg)
	var unsupported *sieve.ErrUnsupported
	if errors.As(err, &unsupported) || (err == nil && !ext.Has("vacation")) {
		writeJSON(w, http.StatusOK, unavailableAutoReply)
		return
	}
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	resp, err := h.read(r.Context(), cfg, ext)
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// read reads the auto-reply from the active script. No active script, or
// one without a recognised block, reads as off.
func (h *autoReplyHandlers) read(ctx context.Context, cfg sieve.SieveConfig, ext sieve.Extensions) (autoReplyResponse, error) {
	resp := autoReplyResponse{Available: true, Dates: datesSupported(ext), Days: autoReplyDefaultDays}
	active, err := activeScript(ctx, h.manager, cfg)
	if err != nil || active == "" {
		return resp, err
	}
	script, err := h.manager.GetScript(ctx, cfg, active)
	if err != nil {
		return autoReplyResponse{}, err
	}
	a, ok := sieve.ParseAutoReply(script.Content)
	if !ok {
		return resp, nil
	}
	today := h.now().UTC().Format(time.DateOnly)
	resp.On, resp.Subject, resp.Body = a.On, a.Subject, a.Body
	resp.Start, resp.End, resp.Days = a.Start, a.End, a.Days
	resp.Ended = a.On && a.End != "" && a.End < today
	resp.Scheduled = a.On && a.Start != "" && a.Start > today
	return resp, nil
}

// datesSupported reports whether the server can limit the auto-reply to
// dates: currentdate needs "date", its :value match "relational".
func datesSupported(ext sieve.Extensions) bool {
	return ext.Has("date") && ext.Has("relational")
}

type autoReplyRequest struct {
	On      bool    `json:"on"`
	Subject string  `json:"subject"`
	Body    string  `json:"body"`
	Start   *string `json:"start"`
	End     *string `json:"end"`
	Days    int     `json:"days"`
}

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// validDate reports whether s is a real YYYY-MM-DD date.
func validDate(s string) bool {
	if !datePattern.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// validate checks the body against docs/api/filters-and-auto-reply.md#save-the-auto-reply and returns
// the auto-reply it asks for, or the 400's message.
func (req autoReplyRequest) validate() (sieve.AutoReply, string) {
	a := sieve.AutoReply{On: req.On, Subject: req.Subject, Body: req.Body, Days: req.Days}
	if req.Start != nil {
		a.Start = *req.Start
	}
	if req.End != nil {
		a.End = *req.End
	}
	switch {
	case a.Subject == "":
		return a, "subject is required"
	case strings.ContainsAny(a.Subject, "\r\n"):
		return a, "subject must be one line"
	case utf8.RuneCountInString(a.Subject) > autoReplyMaxSubject:
		return a, "subject is over 200 characters"
	case a.Body == "":
		return a, "body is required"
	case utf8.RuneCountInString(a.Body) > autoReplyMaxBody:
		return a, "body is over 4,000 characters"
	case a.Days < autoReplyMinDays || a.Days > autoReplyMaxDays:
		return a, "days must be between 1 and 30"
	case a.Start != "" && !validDate(a.Start):
		return a, "start must be a date (YYYY-MM-DD)"
	case a.End != "" && !validDate(a.End):
		return a, "end must be a date (YYYY-MM-DD)"
	case a.Start != "" && a.End != "" && a.Start > a.End:
		return a, "start is after end"
	}
	return a, ""
}

func writeInvalidAutoReply(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": msg})
}

func (h *autoReplyHandlers) put(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	var req autoReplyRequest
	if !decodeJSON(w, r, &req, invalidRequestBody) {
		return
	}
	a, msg := req.validate()
	if msg != "" {
		writeInvalidAutoReply(w, msg)
		return
	}

	cfg, err := resolveSieveConfig(w, r, h.resolve)
	if err != nil {
		return
	}
	ext, err := h.manager.Extensions(r.Context(), cfg)
	var unsupported *sieve.ErrUnsupported
	if errors.As(err, &unsupported) || (err == nil && !ext.Has("vacation")) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "unsupported_extension",
			"message": msgMailUnsupported,
		})
		return
	}
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	if (a.Start != "" || a.End != "") && !datesSupported(ext) {
		writeInvalidAutoReply(w, "the mail server does not support dates")
		return
	}

	address, err := h.address(r.Context(), user)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	block, err := sieve.AutoReplyBlock(a, address)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if err := h.save(r.Context(), cfg, block); err != nil {
		writeAutoReplyError(w, r, err)
		return
	}

	resp, err := h.read(r.Context(), cfg, ext)
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// address is the account's address for :from and :addresses: its address
// (the sign-in address for the primary account), else the IMAP username
// when it is an address, else "" (left out).
func (h *autoReplyHandlers) address(ctx context.Context, user auth.User) (string, error) {
	account, ok := AccountFromContext(ctx)
	if !ok {
		return "", errors.New("api: auto-reply: no account in request context")
	}
	if account.IsPrimary && user.SignInAddress == nil {
		stored, err := h.users.GetUser(ctx, user.ID)
		if err != nil {
			return "", err
		}
		user.SignInAddress = stored.SignInAddress
	}
	return accountAddress(user, auth.AccountSummary{ID: account.ID, IMAPUsername: account.IMAPUsername, IsPrimary: account.IsPrimary}), nil
}

// save writes block into the active script, replacing any block there. With
// no active script it writes Eigenpost's own script (keeping anything else
// already in it) and activates it.
func (h *autoReplyHandlers) save(ctx context.Context, cfg sieve.SieveConfig, block string) error {
	scripts, err := h.manager.ListScripts(ctx, cfg)
	if err != nil {
		return err
	}
	name, exists := "", false
	for _, s := range scripts {
		if s.Active {
			name, exists = s.Name, true
			break
		}
	}
	activate := name == ""
	if activate {
		name = sieve.AutoReplyScriptName
		for _, s := range scripts {
			exists = exists || s.Name == name
		}
	}
	content := ""
	if exists {
		script, err := h.manager.GetScript(ctx, cfg, name)
		if err != nil {
			return err
		}
		content = script.Content
	}
	if err := h.manager.PutScript(ctx, cfg, name, sieve.InsertAutoReply(content, block)); err != nil {
		return err
	}
	if activate {
		return h.manager.SetActive(ctx, cfg, name)
	}
	return nil
}

// writeAutoReplyError maps a ManageSieve failure to the shared error bodies
// with fixed messages: no server name or server text reaches the client
// (docs/api/errors.md#messages-that-never-name-a-mail-server); the detail is logged.
func writeAutoReplyError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *sieve.ErrReauthRequired
	var rejected *sieve.ScriptRejected
	switch {
	case errors.As(err, &reauth):
		slog.Default().InfoContext(r.Context(), "api: auto-reply: sieve login failed", "accountID", r.PathValue("accountID"), "error", err)
		writeJSON(w, http.StatusConflict, map[string]any{"error": "reauth_required", "message": "Sign-in to the mail server failed"})
	case errors.As(err, &rejected):
		slog.Default().InfoContext(r.Context(), "api: auto-reply: script rejected", "accountID", r.PathValue("accountID"), "error", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "script_rejected", "message": "The mail server rejected the auto-reply"})
	case isUnavailable(err):
		slog.Default().WarnContext(r.Context(), "api: auto-reply: sieve server unavailable", "accountID", r.PathValue("accountID"), "error", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "imap_unavailable", "message": mailServerUnavailableMessage})
	default:
		writeInternalError(w, r, err)
	}
}
