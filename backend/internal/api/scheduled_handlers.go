package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/schedule"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// scheduledFolder is the folder scheduled messages wait in, found by name:
// no special-use flag names one.
const scheduledFolder = "Scheduled"

// How far ahead a message may be scheduled. Under a minute it may be
// claimed before the person sees the notice to undo it; past a year it is
// more likely a mistyped date than a plan.
const (
	minScheduleAhead = 60 * time.Second
	maxScheduleAhead = 365 * 24 * time.Hour
)

// ScheduleStore is the part of schedule.Store the handlers use.
type ScheduleStore interface {
	Insert(ctx context.Context, s schedule.Scheduled) (schedule.Scheduled, error)
	ListByAccount(ctx context.Context, accountID string) ([]schedule.Scheduled, error)
	DeleteByUID(ctx context.Context, accountID string, uid uint32) (schedule.Scheduled, error)
}

// ScheduleSender sends a scheduled message now; *schedule.Scheduler is the
// real one. It returns once the send has started, with schedule.ErrNotFound
// or schedule.ErrBusy.
type ScheduleSender interface {
	SendNow(ctx context.Context, accountID string, uid uint32) error
}

// NewScheduledHandlers serves scheduling a message, listing the account's
// schedules, sending one now and cancelling one. locks must be the instance
// the draft and send endpoints use, since scheduling removes a resumed
// draft as sending does.
func NewScheduledHandlers(store ScheduleStore, sender ScheduleSender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled", handleScheduleMessage(store, resolveConfig, resolveIMAP, locks))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/scheduled", handleListScheduled(store, resolveIMAP))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled/{uid}/send", handleSendScheduledNow(sender))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel", handleCancelScheduled(store, resolveIMAP))
	return mux
}

// scheduleRequestBody is Send's body plus when to send it.
type scheduleRequestBody struct {
	composeRequestBody
	SendAt *string `json:"sendAt"`
}

type scheduledMessageResponse struct {
	UID          uint32 `json:"uid"`
	UIDValidity  uint32 `json:"uidValidity"`
	SendAt       string `json:"sendAt"`
	DraftRemoved *bool  `json:"draftRemoved"`
}

type scheduledItem struct {
	UID         uint32  `json:"uid"`
	UIDValidity uint32  `json:"uidValidity"`
	SendAt      string  `json:"sendAt"`
	State       string  `json:"state"`
	Failure     *string `json:"failure"`
}

type scheduledListResponse struct {
	Folder *string         `json:"folder"`
	Items  []scheduledItem `json:"items"`
}

type cancelScheduledResponse struct {
	DraftUID uint32 `json:"draftUid"`
}

// handleScheduleMessage composes the message as Send would, stores it in
// Scheduled and records when to send it. The message's content lives only
// on the mail server.
func handleScheduleMessage(store ScheduleStore, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeInternalError(w, r, errors.New("api: schedule: no authenticated user in request context"))
			return
		}

		var body scheduleRequestBody
		req := &body.composeRequestBody
		if !decodeComposeInto(w, r, &body, req) || !checkSendFields(w, req) {
			return
		}
		sendAt, ok := parseSendAt(w, body.SendAt, time.Now())
		if !ok {
			return
		}
		// It's sent with the account's outgoing server later; one that
		// has none would only fail then.
		if _, ok := resolveSendConfig(w, r, resolveConfig, accountID); !ok {
			return
		}

		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			raw, ok := composeScheduled(w, r, engine, *req)
			if !ok {
				return
			}
			folder, err := engine.EnsureFolder(r.Context(), scheduledFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			// \Seen: it's the person's own message, not mail to read.
			uidValidity, uid, err := engine.AppendTo(r.Context(), folder, []string{`\Seen`}, raw)
			if err != nil {
				writeDraftError(w, r, err)
				return
			}

			row := schedule.Scheduled{
				UserID:      user.ID,
				AccountID:   accountID,
				Folder:      folder,
				UIDValidity: uidValidity,
				UID:         uid,
				SendAt:      sendAt,
			}
			if o := req.Origin; o != nil {
				row.Origin = &schedule.Origin{Folder: o.Folder, UID: o.UID, UIDValidity: o.UIDValidity, Kind: o.Action}
			}
			row, err = store.Insert(r.Context(), row)
			if err != nil {
				// Without its row the stored copy would never be sent; take
				// it out again so it isn't mistaken for a scheduled one.
				if delErr := engine.DeleteUID(r.Context(), folder, uid, uidValidity); delErr != nil {
					slog.Default().Warn("api: schedule: not recorded, and the stored copy wasn't removed", "accountID", accountID, "uid", uid, "error", delErr)
				}
				writeInternalError(w, r, err)
				return
			}

			resp := scheduledMessageResponse{UID: row.UID, UIDValidity: row.UIDValidity, SendAt: formatSendAt(row.SendAt)}
			if req.DraftUID != nil {
				removed := removeDraft(r.Context(), engine, locks, accountID, *req.DraftUID)
				resp.DraftRemoved = &removed
			}
			writeJSON(w, http.StatusCreated, resp)
		})
	}
}

// composeScheduled composes req as Send would deliver it, Bcc kept: the
// Bcc recipients are read back from it at send time and dropped from what
// goes out. On failure it has written the response.
func composeScheduled(w http.ResponseWriter, r *http.Request, engine imap.Engine, req composeRequestBody) ([]byte, bool) {
	msg := toOutgoingMessage(req)
	var extras composeExtras
	if !extras.attach(w, r, engine, req, &msg) {
		return nil, false
	}
	defer extras.release()
	if err := msg.Validate(); err != nil {
		writeSmtpError(w, r, err)
		return nil, false
	}
	raw, err := smtp.ComposeStored(msg, smtp.GenerateMessageID(msg.From), time.Now())
	if err != nil {
		writeComposeError(w, r, &extras, "message", err)
		return nil, false
	}
	return raw, true
}

// removeDraft deletes the draft a scheduled message was resumed from, as a
// send does. The message is safely stored by then, so a failure is only
// reported.
func removeDraft(ctx context.Context, engine imap.Engine, locks *AccountLocks, accountID string, draftUID uint32) bool {
	unlock := locks.Lock(accountID)
	err := engine.DeleteDraft(ctx, draftUID)
	unlock()
	if err != nil {
		slog.Default().Warn("api: schedule: message stored but draft not removed", "accountID", accountID, "draftUid", draftUID, "error", err)
		return false
	}
	return true
}

// parseSendAt reads sendAt, which must lie between a minute and a year
// after now. On failure it writes 400 invalid_request and returns false.
func parseSendAt(w http.ResponseWriter, raw *string, now time.Time) (time.Time, bool) {
	invalid := func(message string) (time.Time, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": message,
			"field":   "sendAt",
		})
		return time.Time{}, false
	}
	if raw == nil || *raw == "" {
		return invalid("sendAt is required")
	}
	sendAt, err := time.Parse(time.RFC3339, *raw)
	if err != nil {
		return invalid("sendAt must be an RFC 3339 time")
	}
	switch {
	case sendAt.Before(now.Add(minScheduleAhead)):
		return invalid("sendAt must be at least a minute ahead")
	case sendAt.After(now.Add(maxScheduleAhead)):
		return invalid("sendAt must be at most a year ahead")
	}
	return sendAt.UTC(), true
}

func formatSendAt(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func handleListScheduled(store ScheduleStore, resolveIMAP ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			resp := scheduledListResponse{Items: []scheduledItem{}}
			folder, err := engine.FindFolder(r.Context(), scheduledFolder)
			var notFound *imap.ErrNotFound
			switch {
			case errors.As(err, &notFound):
				// Never scheduled anything here yet.
			case err != nil:
				writeImapError(w, r, err)
				return
			default:
				resp.Folder = &folder
			}

			rows, err := store.ListByAccount(r.Context(), accountID)
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			for _, row := range rows {
				item := scheduledItem{
					UID:         row.UID,
					UIDValidity: row.UIDValidity,
					SendAt:      formatSendAt(row.SendAt),
					State:       string(row.State),
				}
				if row.Failure != "" {
					failure := string(row.Failure)
					item.Failure = &failure
				}
				resp.Items = append(resp.Items, item)
			}
			writeJSON(w, http.StatusOK, resp)
		})
	}
}

func handleSendScheduledNow(sender ScheduleSender) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := parseDraftUID(w, r)
		if !ok {
			return
		}
		if err := sender.SendNow(r.Context(), r.PathValue("accountID"), uid); err != nil {
			writeScheduleError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

// handleCancelScheduled ends a schedule and moves its message back to
// Drafts, so Edit is cancel, then open the draft.
func handleCancelScheduled(store ScheduleStore, resolveIMAP ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		uid, ok := parseDraftUID(w, r)
		if !ok {
			return
		}
		// The session comes first: with the server unreachable the schedule
		// stays as it was.
		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			row, err := store.DeleteByUID(r.Context(), accountID, uid)
			if err != nil {
				writeScheduleError(w, r, err)
				return
			}
			draftUID, err := engine.MoveToDrafts(r.Context(), row.Folder, row.UID, row.UIDValidity)
			if err != nil {
				restoreSchedule(r.Context(), store, row, err)
				writeDraftError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, cancelScheduledResponse{DraftUID: draftUID})
		})
	}
}

// restoreSchedule puts back a waiting schedule whose message couldn't be
// moved to Drafts, so it still goes out as planned. A failed one stays
// cancelled: put back, it would be sent at once, and a send that may
// already have happened would happen twice. A message that's gone needs
// no schedule.
func restoreSchedule(ctx context.Context, store ScheduleStore, row schedule.Scheduled, moveErr error) {
	log := slog.Default().With("accountID", row.AccountID, "uid", row.UID)
	var notFound *imap.ErrNotFound
	var changed *imap.ErrUIDValidityChanged
	if row.State != schedule.StateWaiting || errors.As(moveErr, &notFound) || errors.As(moveErr, &changed) {
		log.Warn("api: cancel schedule: message not moved to Drafts; schedule ended", "error", moveErr)
		return
	}
	if _, err := store.Insert(context.WithoutCancel(ctx), row); err != nil {
		log.Error("api: cancel schedule: message not moved to Drafts, and the schedule couldn't be restored", "error", err, "moveError", moveErr)
	}
}

// writeScheduleError maps the schedule errors in front of the shared ones.
func writeScheduleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, schedule.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "not_found",
			"message": msgNotFound,
		})
	case errors.Is(err, schedule.ErrBusy):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "schedule_busy",
			"message": "It's being sent right now",
		})
	default:
		writeInternalError(w, r, err)
	}
}
