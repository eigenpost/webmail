package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Request body limits (specs/011-review-fixes research.md R5, B19). The
// compose limit (maxComposeRequestBytes) lives with the compose body type.
const (
	// maxJSONBodyBytes caps every JSON request body except compose/send and
	// drafts.
	maxJSONBodyBytes = 64 << 10
	// maxSieveScriptBytes caps a PUT Sieve script body.
	maxSieveScriptBytes = 1 << 20
)

// bodyErrorStyle is the 400 a handler group answers a malformed JSON body
// with. The mail and folder routes use bad_request, the auth and account
// routes invalid_request (contracts/error-codes.md); decodeJSON keeps each
// group's existing code and message prefix.
type bodyErrorStyle struct {
	code   string
	prefix string
}

var (
	badRequestBody     = bodyErrorStyle{code: "bad_request", prefix: "invalid request body: "}
	invalidRequestBody = bodyErrorStyle{code: "invalid_request", prefix: "malformed JSON request body: "}
)

// decodeJSON decodes r's body into dst, reading at most maxJSONBodyBytes.
// On failure it writes the response itself and returns false: 413
// payload_too_large for an oversized body, otherwise a 400 in style.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	return decodeJSONBody(w, r, dst, style, false)
}

// decodeStrictJSON is decodeJSON for a request whose shape is closed: a
// field dst doesn't have is a 400 in style, like any other malformed body.
func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	return decodeJSONBody(w, r, dst, style, true)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle, strict bool) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   style.code,
			"message": style.prefix + err.Error(),
		})
		return false
	}
	return true
}

// decodeOptionalJSON is decodeJSON for a route whose body may be absent:
// an empty body (no bytes at all) leaves dst unchanged and succeeds; any
// other body must be valid JSON as with decodeJSON.
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	if isBodyTooLarge(err) {
		writePayloadTooLarge(w, maxJSONBodyBytes)
		return false
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":   style.code,
		"message": style.prefix + err.Error(),
	})
	return false
}

// isBodyTooLarge reports whether err comes from an http.MaxBytesReader
// whose limit was exceeded.
func isBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// writePayloadTooLarge writes 413 payload_too_large for a body over limit
// bytes.
func writePayloadTooLarge(w http.ResponseWriter, limit int64) {
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error":   "payload_too_large",
		"message": "request body exceeds the " + formatByteLimit(limit) + " limit",
	})
}

// formatByteLimit renders limit in MiB when it is a whole number of them,
// otherwise in KiB.
func formatByteLimit(limit int64) string {
	if limit%(1<<20) == 0 {
		return strconv.FormatInt(limit>>20, 10) + " MiB"
	}
	return strconv.FormatInt(limit>>10, 10) + " KiB"
}

// parseUID parses the {uid} path value as a 32-bit IMAP UID. On failure it
// writes 400 bad_request and returns false.
func parseUID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	uid64, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid uid path parameter: " + err.Error(),
		})
		return 0, false
	}
	return uint32(uid64), true
}

// withEngine resolves the engine for the request's {accountID}, runs fn
// with it and closes it once fn returns. A resolve failure is written with
// writeErr and fn is not called. Anything fn defers (such as closing a
// streamed body) runs before the engine is closed.
func withEngine(w http.ResponseWriter, r *http.Request, resolve ImapResolver, writeErr func(http.ResponseWriter, *http.Request, error), fn func(engine imap.Engine)) {
	engine, err := resolve(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	defer closeEngine(r.Context(), engine)
	fn(engine)
}

// closeEngine closes (or, for a pooled lease, releases) engine. The
// response is already decided by then, so a failure is logged.
func closeEngine(ctx context.Context, engine imap.Engine) {
	if err := engine.Close(ctx); err != nil {
		slog.Default().Warn("api: closing IMAP engine failed", "error", err)
	}
}

// Message list page size (specs/011-review-fixes research.md R4, B9).
const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// parseListLimit reads the `limit` query parameter of a message list: absent
// or empty gives defaultListLimit; otherwise it must be an integer from 1 to
// maxListLimit. On failure it writes 400 bad_request and returns false.
func parseListLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultListLimit, true
	}
	limit, err := strconv.Atoi(v)
	if err != nil || limit < 1 || limit > maxListLimit {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid limit query parameter: want an integer from 1 to " + strconv.Itoa(maxListLimit) + ", got " + strconv.Quote(v),
		})
		return 0, false
	}
	return limit, true
}

// mailServerUnavailableMessage is the whole message of every 5xx other than
// 500: the mail server's host, the DNS server and the dial error stay in the
// server log (specs/016 US1.4: never reveal server details).
const mailServerUnavailableMessage = "Mail server not responding."

// publicServerError returns a 5xx body with its message replaced by the
// generic one for its status, logging the replaced detail. Only the
// message changes; the error code and any other field stay.
func publicServerError(status int, v any) any {
	body, ok := v.(map[string]any)
	if !ok {
		return v
	}
	detail, has := body["message"]
	if !has {
		return v
	}
	generic := mailServerUnavailableMessage
	if status == http.StatusInternalServerError {
		generic = internalErrorMessage
	}
	if detail == generic {
		return v
	}
	slog.Default().Warn("api: server error", "status", status, "error", body["error"], "detail", detail)
	out := make(map[string]any, len(body))
	for k, val := range body {
		out[k] = val
	}
	out["message"] = generic
	return out
}
