package api

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/imapio/webmail/backend/internal/imap"
)

func handleSetFlags(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body struct {
			Add         []string `json:"add"`
			Remove      []string `json:"remove"`
			UIDValidity uint32   `json:"uidValidity"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SetFlags(r.Context(), folder, uid, body.UIDValidity, body.Add, body.Remove); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

func handleMoveMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body moveRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			dest, err := engine.Move(r.Context(), folder, uid, body.UIDValidity, body.DestFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			// contracts/rest-api.md: 200 (not 204) -- the body carries the moved
			// message's new UID in destFolder, since IMAP UIDs are only unique
			// within one mailbox. null when the server didn't report one
			// (no UIDPLUS) -- never a guessed/stale value.
			writeJSON(w, http.StatusOK, destUIDResponse(dest))
		})
	}
}

// moveRequest is the body of the move and copy routes. UIDValidity is the
// source folder's, optional.
type moveRequest struct {
	DestFolder  string `json:"destFolder"`
	UIDValidity uint32 `json:"uidValidity"`
}

// destUIDResponse renders where a moved or copied message landed:
// {"newUid": n, "uidValidity": v}, or {"newUid": null} without a COPYUID.
// Built as a map so an unknown UID is an explicit null rather than omitted.
func destUIDResponse(dest imap.DestUID) map[string]any {
	if !dest.Known {
		return map[string]any{"newUid": nil}
	}
	return map[string]any{"newUid": dest.UID, "uidValidity": dest.UIDValidity}
}

// handleCopyMessage implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy
// (contracts/search-folder-api.md). Mirrors handleMoveMessage's
// response shape exactly, except the original message is left in place in
// {folder} (Engine.Copy, unlike Engine.Move).
func handleCopyMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body moveRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			dest, err := engine.Copy(r.Context(), folder, uid, body.UIDValidity, body.DestFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			// contracts/search-folder-api.md: 200 (not 204) -- the body carries
			// the copied message's new UID in destFolder, null when the server
			// didn't report one (no UIDPLUS) -- never a guessed/stale value,
			// same contract as the existing move endpoint.
			writeJSON(w, http.StatusOK, destUIDResponse(dest))
		})
	}
}

// handlePermanentDelete implements
// POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete
// (contracts/search-folder-api.md). {uid} is the message's UID
// *within Trash* -- Engine.PermanentDelete takes no folder argument and
// always resolves Trash internally, so this endpoint's path
// itself makes that scoping visible rather than accepting an arbitrary
// {folder}.
func handlePermanentDelete(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		// The body is optional: older callers send none.
		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
		}
		if !decodeOptionalJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.PermanentDelete(r.Context(), uid, body.UIDValidity); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleDeleteAll implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all.
// Body {uidValidity, uidNext}, both required:
// the folder as the person saw it when confirming. Answers
// {"count": n, "result": "moved" | "deleted"}.
func handleDeleteAll(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
			UIDNext     uint32 `json:"uidNext"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		if body.UIDValidity == 0 || body.UIDNext == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity and uidNext are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			res, err := engine.DeleteAll(r.Context(), folder, body.UIDValidity, body.UIDNext)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := map[string]any{
				"count":  res.Count,
				"result": res.Result,
			}
			if res.Moved != nil {
				ranges := make([][2]uint32, len(res.Moved.UIDs))
				for i, r := range res.Moved.UIDs {
					ranges[i] = [2]uint32{r.First, r.Last}
				}
				out["moved"] = map[string]any{
					"folder":      res.Moved.Folder,
					"uidValidity": res.Moved.UIDValidity,
					"uids":        ranges,
				}
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}

// maxMoveUIDRanges bounds move-uids' body: a COPYUID set from one Delete all
// is a handful of ranges.
const maxMoveUIDRanges = 1000

// handleMoveUIDs implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids, the Undo
// of Delete all. Body {uidValidity,
// uids: [[first, last], ...], destFolder}; answers 204.
func handleMoveUIDs(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32      `json:"uidValidity"`
			UIDs        [][2]uint32 `json:"uids"`
			DestFolder  string      `json:"destFolder"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		valid := body.UIDValidity != 0 && body.DestFolder != "" && len(body.UIDs) > 0 && len(body.UIDs) <= maxMoveUIDRanges
		uids := make([]imap.UIDRange, 0, len(body.UIDs))
		for _, pair := range body.UIDs {
			if pair[0] == 0 || pair[0] > pair[1] {
				valid = false
				break
			}
			uids = append(uids, imap.UIDRange{First: pair[0], Last: pair[1]})
		}
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity, uids and destFolder are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.MoveUIDs(r.Context(), folder, body.UIDValidity, uids, body.DestFolder); err != nil {
				writeImapError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleMarkAllRead implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read. Body
// {uidValidity, uidNext}, both required: the folder as the person saw it, so
// mail arriving meanwhile stays unread. Answers {"count": n, "uids"?: [[first,
// last], ...]}, the UIDs Undo marks unread again.
func handleMarkAllRead(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
			UIDNext     uint32 `json:"uidNext"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		if body.UIDValidity == 0 || body.UIDNext == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity and uidNext are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			res, err := engine.MarkAllRead(r.Context(), folder, body.UIDValidity, body.UIDNext)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := map[string]any{"count": res.Count}
			if len(res.UIDs) > 0 {
				ranges := make([][2]uint32, len(res.UIDs))
				for i, r := range res.UIDs {
					ranges[i] = [2]uint32{r.First, r.Last}
				}
				out["uids"] = ranges
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}

// handleFlagsUIDs implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids, Undo of
// Mark all as read. Body {uidValidity, uids: [[first, last], ...], add,
// remove}; answers 204.
func handleFlagsUIDs(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32      `json:"uidValidity"`
			UIDs        [][2]uint32 `json:"uids"`
			Add         []string    `json:"add"`
			Remove      []string    `json:"remove"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		valid := body.UIDValidity != 0 && len(body.UIDs) > 0 && len(body.UIDs) <= imap.MaxUIDRanges &&
			len(body.Add)+len(body.Remove) > 0 && !slices.Contains(body.Add, "") && !slices.Contains(body.Remove, "")
		uids := make([]imap.UIDRange, 0, len(body.UIDs))
		for _, pair := range body.UIDs {
			if pair[0] == 0 || pair[0] > pair[1] {
				valid = false
				break
			}
			uids = append(uids, imap.UIDRange{First: pair[0], Last: pair[1]})
		}
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity, uids and a flag to add or remove are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SetFlagsUIDs(r.Context(), folder, body.UIDValidity, uids, body.Add, body.Remove); err != nil {
				writeImapError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// maxBulkTargets is the contract's cap on one bulk request,
// enforced here at the handler layer (not inside internal/imap),
// before any Engine call, so a caller submitting an
// over-cap batch gets a clean 413 batch_too_large with nothing touched, rather
// than internal/imap's Bulk* methods (which accept whatever target list
// they're given) silently processing part of an oversized request.
const maxBulkTargets = 500

// bulkActionRequest mirrors the request body shape documented in
// contracts/search-folder-api.md's POST .../messages/bulk endpoint. add/
// remove are only meaningful for action == "set_flags"; destFolder is only
// meaningful for action == "move" (action == "delete" always targets the
// account's resolved Trash folder, same as the existing move-to-Trash
// semantics -- Engine.BulkDelete takes no destFolder argument at all;
// "spam" and "not_spam" move to the junk-role folder and INBOX).
type bulkActionRequest struct {
	Action     string              `json:"action"`
	Targets    []bulkTargetRequest `json:"targets"`
	Add        []string            `json:"add"`
	Remove     []string            `json:"remove"`
	DestFolder string              `json:"destFolder"`
}

// bulkTargetRequest mirrors one entry of the request body's "targets" array.
type bulkTargetRequest struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
}

// handleBulkAction implements POST /api/v1/accounts/{accountID}/messages/bulk
// (contracts/search-folder-api.md). Dispatches on the
// request body's "action" field to Engine.BulkSetFlags/BulkMove/BulkDelete
// (or BulkSpam for "spam"/"not_spam";
// "spam" without a junk folder is 422 no_junk_folder) and maps each per-target imap.BulkResult to the contract's "results"
// response shape -- always a 200 OK with a per-item error field, never a
// single ambiguous request-level success/failure, except for the
// request-shape rejections below (empty/oversized targets, unknown action),
// which are all validated before any Engine/resolve call is made.
func handleBulkAction(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body bulkActionRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		if len(body.Targets) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "targets must be non-empty",
			})
			return
		}
		// Reject before any Engine call so nothing is touched.
		if len(body.Targets) > maxBulkTargets {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":   "batch_too_large",
				"message": "targets must not exceed " + strconv.Itoa(maxBulkTargets) + " entries",
			})
			return
		}

		switch body.Action {
		case "set_flags", "move", "delete", "permanent_delete", "spam", "not_spam":
			// valid -- handled below.
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "unknown action: " + body.Action,
			})
			return
		}

		targets := make([]imap.BulkTarget, len(body.Targets))
		for i, t := range body.Targets {
			targets[i] = imap.BulkTarget{Folder: t.Folder, UID: t.UID, UIDValidity: t.UIDValidity}
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			var results []imap.BulkResult
			// spamDest is where spam/not_spam move to, echoed in each result.
			var spamDest string
			switch body.Action {
			case "set_flags":
				results = engine.BulkSetFlags(r.Context(), targets, body.Add, body.Remove)
			case "move":
				results = engine.BulkMove(r.Context(), targets, body.DestFolder)
			case "delete":
				results = engine.BulkDelete(r.Context(), targets)
			case "permanent_delete":
				results = engine.BulkPermanentDelete(r.Context(), targets)
			case "spam":
				junk, err := engine.ResolveSpecialFolder(r.Context(), imap.SpecialFolderJunk)
				if err != nil {
					writeJunkFolderError(w, r, err)
					return
				}
				spamDest = junk
				results = engine.BulkSpam(r.Context(), targets, true, junk)
			case "not_spam":
				spamDest = "INBOX"
				results = engine.BulkSpam(r.Context(), targets, false, spamDest)
			}
			spamAction := body.Action == "spam" || body.Action == "not_spam"

			// contracts/search-folder-api.md: "newUid" is present for both
			// action == "move" and action == "delete" results -- BulkDelete is
			// implemented as a move to the resolved Trash folder (Engine.BulkDelete),
			// so the engine already populates NewUID/NewUIDKnown for delete the same
			// way it does for move, and the frontend's bulk-undo path (moving a
			// deleted/moved message back to its source folder) needs that UID for
			// delete results just as much as it does for move. Built via
			// map[string]any (rather than a fixed struct) for the same reason
			// handleMoveMessage/handleCopyMessage already do: a present-but-null
			// field (no UIDPLUS) must render as JSON null, not be silently omitted,
			// which a pointer+omitempty struct field can't distinguish from "this
			// action doesn't have this field at all". set_flags results never carry
			// a "newUid" field -- nothing moved, so there is no new UID to report.
			out := make([]map[string]any, 0, len(results))
			for _, res := range results {
				var errJSON any
				if res.Err != nil {
					errJSON = bulkTargetError(res.Err)
				}
				item := map[string]any{
					"folder": res.Folder,
					"uid":    res.UID,
					"error":  errJSON,
				}
				if spamAction {
					// Shaped like move's, plus ok and destFolder.
					item["ok"] = res.Err == nil
					item["destFolder"] = spamDest
				}
				if body.Action == "move" || body.Action == "delete" || spamAction {
					// The destination's uidValidity goes with a known newUid:
					// a UID means nothing without the uidValidity it belongs to.
					item["newUid"] = nil
					if res.NewUIDKnown {
						item["newUid"] = res.NewUID
						item["uidValidity"] = res.NewUIDValidity
					}
				}
				out = append(out, item)
			}

			writeJSON(w, http.StatusOK, map[string]any{"results": out})
		})
	}
}
