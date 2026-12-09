package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// FiltersManager is what the filters routes need from ManageSieve: the
// script operations and the server's Sieve extensions. *sieve.Pool and
// *sieve.Client implement it.
type FiltersManager = AutoReplyManager

type filtersHandlers struct {
	manager FiltersManager
	resolve SieveConfigResolver
	imap    ImapResolver
}

// NewFiltersHandlers serves the filter rules: GET and PUT
// /api/v1/accounts/{accountID}/filters and POST .../filters/activate. The
// rules are a block Eigenpost owns in its own script (sieve.ScriptName);
// resolveIMAP finds the Trash folder a delete files into.
func NewFiltersHandlers(manager FiltersManager, resolve SieveConfigResolver, resolveIMAP ImapResolver) http.Handler {
	h := &filtersHandlers{manager: manager, resolve: resolve, imap: resolveIMAP}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/filters", h.get)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/filters", h.put)
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/filters/activate", h.activate)
	return mux
}

type filterExtensions struct {
	Mailbox    bool `json:"mailbox"`
	IMAP4Flags bool `json:"imap4flags"`
	Copy       bool `json:"copy"`
}

type filtersResponse struct {
	Rules       []sieve.Rule     `json:"rules"`
	Extensions  filterExtensions `json:"extensions"`
	Active      bool             `json:"active"`
	OtherActive *string          `json:"otherActive"`
}

type filtersRequest struct {
	Rules []sieve.Rule `json:"rules"`
}

// filtersState is the account's scripts as the routes need them.
type filtersState struct {
	active  string // the active script's name, or ""
	exists  bool   // Eigenpost's script exists
	content string // Eigenpost's script, when it exists
}

func (h *filtersHandlers) get(w http.ResponseWriter, r *http.Request) {
	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	// Rules that can't be read (no block yet, or a header broken by hand)
	// show as none; the next save writes a fresh block.
	rules, _ := sieve.ReadRules(st.content)
	writeJSON(w, http.StatusOK, filtersBody(rules, ext, st.active))
}

func (h *filtersHandlers) put(w http.ResponseWriter, r *http.Request) {
	var req filtersRequest
	if !decodeFiltersBody(w, r, &req) {
		return
	}
	if req.Rules == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "rules is required"})
		return
	}
	if err := sieve.ValidateRules(req.Rules); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": err.Error()})
		return
	}

	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	if err := sieve.CheckActions(req.Rules, ext); err != nil {
		var unavailable *sieve.ActionUnavailableError
		if errors.As(err, &unavailable) {
			writeActionUnavailable(w, unavailable.Action)
		} else {
			writeInternalError(w, r, err)
		}
		return
	}

	trash := ""
	if sieve.HasDelete(req.Rules) {
		var ok bool
		if trash, ok = h.trash(w, r); !ok {
			return
		}
	}
	block, err := sieve.RulesBlock(req.Rules, ext, trash)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}

	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	script := sieve.InsertRules(st.content, block, sieve.RulesRequire(req.Rules, ext))
	if err := h.manager.PutScript(r.Context(), cfg, sieve.ScriptName, script); err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	// Like the auto-reply, the rules take over only an account with no
	// active script; another active script stays so, and the reply says so.
	if st.active == "" {
		if err := h.manager.SetActive(r.Context(), cfg, sieve.ScriptName); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
		st.active = sieve.ScriptName
	}
	writeJSON(w, http.StatusOK, filtersBody(req.Rules, ext, st.active))
}

func (h *filtersHandlers) activate(w http.ResponseWriter, r *http.Request) {
	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	if !st.exists {
		// No rules saved yet: an empty rules block, so there is a script to
		// make active and it reads as no rules.
		block, err := sieve.RulesBlock(nil, ext, "")
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		st.content = sieve.InsertRules("", block, nil)
		if err := h.manager.PutScript(r.Context(), cfg, sieve.ScriptName, st.content); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
	}
	if st.active != sieve.ScriptName {
		// The auto-reply runs from the active script, so it comes along.
		if err := activateWithAutoReply(r.Context(), h.manager, cfg, sieve.ScriptName); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
	}
	rules, _ := sieve.ReadRules(st.content)
	writeJSON(w, http.StatusOK, filtersBody(rules, ext, sieve.ScriptName))
}

// begin resolves the account's Sieve settings and reads the server's
// extensions, writing the error response itself when either fails.
func (h *filtersHandlers) begin(w http.ResponseWriter, r *http.Request) (sieve.SieveConfig, sieve.Extensions, bool) {
	cfg, err := resolveSieveConfig(w, r, h.resolve)
	if err != nil {
		return sieve.SieveConfig{}, nil, false
	}
	ext, err := h.manager.Extensions(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return sieve.SieveConfig{}, nil, false
	}
	return cfg, ext, true
}

// state reads which script is active and Eigenpost's script.
func (h *filtersHandlers) state(ctx context.Context, cfg sieve.SieveConfig) (filtersState, error) {
	scripts, err := h.manager.ListScripts(ctx, cfg)
	if err != nil {
		return filtersState{}, err
	}
	var st filtersState
	for _, s := range scripts {
		if s.Active {
			st.active = s.Name
		}
		if s.Name == sieve.ScriptName {
			st.exists = true
		}
	}
	if !st.exists {
		return st, nil
	}
	script, err := h.manager.GetScript(ctx, cfg, sieve.ScriptName)
	if err != nil {
		return filtersState{}, err
	}
	st.content = script.Content
	return st, nil
}

// trash resolves the account's Trash folder through the IMAP folder roles.
// An account without one can't delete by filter: 409, like any action the
// server can't do.
func (h *filtersHandlers) trash(w http.ResponseWriter, r *http.Request) (string, bool) {
	engine, err := h.imap(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeImapError(w, r, err)
		return "", false
	}
	defer closeEngine(r.Context(), engine)
	name, err := engine.ResolveSpecialFolder(r.Context(), imap.SpecialFolderTrash)
	var unsupported *imap.ErrUnsupported
	switch {
	case errors.As(err, &unsupported):
		writeActionUnavailable(w, sieve.ActionDelete)
		return "", false
	case err != nil:
		writeImapError(w, r, err)
		return "", false
	}
	return name, true
}

func filtersBody(rules []sieve.Rule, ext sieve.Extensions, active string) filtersResponse {
	if rules == nil {
		rules = []sieve.Rule{}
	}
	resp := filtersResponse{
		Rules: rules,
		Extensions: filterExtensions{
			Mailbox:    ext.Has("mailbox"),
			IMAP4Flags: ext.Has("imap4flags"),
			Copy:       ext.Has("copy"),
		},
		Active: active == sieve.ScriptName,
	}
	if active != "" && active != sieve.ScriptName {
		resp.OtherActive = &active
	}
	return resp
}

func writeActionUnavailable(w http.ResponseWriter, action string) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":   "filter_action_unavailable",
		"message": "Not offered by this mail server: " + action,
	})
}

// decodeFiltersBody decodes a PUT body. It may be as large as a script:
// 200 rules with long values are well over the usual JSON limit.
func decodeFiltersBody(w http.ResponseWriter, r *http.Request, dst *filtersRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSieveScriptBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxSieveScriptBytes)
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   invalidRequestBody.code,
			"message": invalidRequestBody.prefix + err.Error(),
		})
		return false
	}
	return true
}
