package api

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// rfc3339 is t as the contract writes times.
func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func queuedJSON(q mailadmin.MoxQueued) map[string]any {
	var last any
	if q.LastAttempt != nil {
		last = rfc3339(*q.LastAttempt)
	}
	return map[string]any{
		"id": strconv.FormatInt(q.ID, 10), "from": q.From, "to": q.To, "subject": q.Subject, "size": q.Size,
		"queuedAt": rfc3339(q.Queued), "attempts": q.Attempts, "maxAttempts": q.MaxAttempts,
		"nextAttemptAt": rfc3339(q.NextAttempt), "lastAttemptAt": last, "lastError": orNull(q.LastError), "held": q.Held,
	}
}

// atDomain reports whether address is at domain, which is "" for every
// domain.
func atDomain(address, domain string) bool {
	return domain == "" || strings.HasSuffix(strings.ToLower(address), "@"+domain)
}

func (h *mailAdminHandlers) listQueue(w http.ResponseWriter, r *http.Request, _ string) {
	domain := normalDomain(r.URL.Query().Get("domain"))
	queue, err := h.Server.Queue(r.Context())
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(queue))
	for _, q := range queue {
		if atDomain(q.From, domain) || atDomain(q.To, domain) {
			out = append(out, queuedJSON(q))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// queueID is the path's message id, or false after answering 404.
func queueID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return 0, false
	}
	return id, true
}

func (h *mailAdminHandlers) retryQueued(w http.ResponseWriter, r *http.Request, adminID string) {
	id, ok := queueID(w, r)
	if !ok {
		return
	}
	if err := h.Server.QueueRetry(r.Context(), id); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "queue.retry", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (h *mailAdminHandlers) holdQueued(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Held *bool `json:"held"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Held == nil {
		writeInvalid(w, "held", "held is required")
		return
	}
	id, ok := queueID(w, r)
	if !ok {
		return
	}
	if err := h.Server.QueueHold(r.Context(), id, *body.Held); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	action := "queue.release"
	if *body.Held {
		action = "queue.hold"
	}
	audit(r, h.Activity, adminID, action, r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// removeQueued takes the message out of the queue without telling its sender.
func (h *mailAdminHandlers) removeQueued(w http.ResponseWriter, r *http.Request, adminID string) {
	id, ok := queueID(w, r)
	if !ok {
		return
	}
	if err := h.Server.QueueDrop(r.Context(), id); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "queue.remove", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// queueActionsMost is how many messages one queue action may name.
const queueActionsMost = 500

// queueActions are the changes queue/actions makes, with the activity log's
// action for each message changed.
var queueActions = map[string]struct {
	action mailadmin.QueueAction
	log    string
}{
	"retry":   {mailadmin.QueueRetryNow, "queue.retry"},
	"hold":    {mailadmin.QueueHoldBack, "queue.hold"},
	"release": {mailadmin.QueueRelease, "queue.release"},
	"remove":  {mailadmin.QueueRemove, "queue.remove"},
}

// queueAction makes one change to many queued messages in one call to the
// mail server. Messages no longer queued, and ids that never could be, are
// answered as gone rather than failing the rest.
func (h *mailAdminHandlers) queueAction(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	change, ok := queueActions[body.Action]
	if !ok {
		writeInvalid(w, "action", "action is retry, hold, release or remove")
		return
	}
	if len(body.IDs) > queueActionsMost {
		writeInvalid(w, "ids", "at most "+strconv.Itoa(queueActionsMost)+" ids at once")
		return
	}
	gone := []string{}
	ids := make([]int64, 0, len(body.IDs))
	for _, v := range body.IDs {
		id, err := strconv.ParseInt(v, 10, 64)
		switch {
		case err != nil || id <= 0:
			if !slices.Contains(gone, v) {
				gone = append(gone, v)
			}
		case !slices.Contains(ids, id):
			ids = append(ids, id)
		}
	}
	changed, err := h.Server.QueueApply(r.Context(), change.action, ids)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	done := make([]string, 0, len(changed))
	for _, id := range ids {
		s := strconv.FormatInt(id, 10)
		if !slices.Contains(changed, id) {
			gone = append(gone, s)
			continue
		}
		done = append(done, s)
		audit(r, h.Activity, adminID, change.log, s)
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": done, "gone": gone})
}

// days is the query's days between 1 and most, fallback when absent, or
// false after answering 400.
func days(w http.ResponseWriter, r *http.Request, fallback, most int) (int, bool) {
	v := r.URL.Query().Get("days")
	if v == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > most {
		writeInvalid(w, "days", "days is a number from 1 to "+strconv.Itoa(most))
		return 0, false
	}
	return n, true
}

// queueHistory answers the messages that finished in the last days, sent
// from or to the domain when one is asked for, sent by the mailbox and only
// the failed or delivered ones when asked, failed first, then newest.
func (h *mailAdminHandlers) queueHistory(w http.ResponseWriter, r *http.Request, _ string) {
	n, ok := days(w, r, 7, 30)
	if !ok {
		return
	}
	filter, ok := h.historyFilter(w, r)
	if !ok {
		return
	}
	domain := normalDomain(r.URL.Query().Get("domain"))
	retired, err := h.Server.RetiredMatching(r.Context(), h.now().AddDate(0, 0, -n), filter)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	retired = slices.DeleteFunc(retired, func(m mailadmin.MoxRetired) bool {
		return !atDomain(m.From, domain) && !atDomain(m.To, domain)
	})
	slices.SortStableFunc(retired, func(a, b mailadmin.MoxRetired) int {
		failed := func(m mailadmin.MoxRetired) int {
			if m.Delivered {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(failed(a), failed(b)), b.Finished.Compare(a.Finished))
	})
	out := make([]map[string]any, 0, len(retired))
	for _, m := range retired {
		out = append(out, map[string]any{
			"id": strconv.FormatInt(m.ID, 10), "from": m.From, "to": m.To, "subject": m.Subject,
			"finishedAt": rfc3339(m.Finished), "delivered": m.Delivered, "attempts": m.Attempts, "lastError": orNull(m.LastError),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// listBlocklists answers whether the server's addresses are on the
// blocklists it watches: the last status while fresh, else a new one, waited
// for, since this page is about it.
func (h *mailAdminHandlers) listBlocklists(w http.ResponseWriter, r *http.Request, _ string) {
	result, err := h.blocklists.get(r.Context(), "", false)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(result.value))
	for _, b := range result.value {
		out = append(out, map[string]any{"ip": b.IP, "list": b.List, "listed": b.Listed, "detail": b.Detail})
	}
	writeJSON(w, http.StatusOK, out)
}

// deliverabilityReports sums the DMARC and TLS reports other servers sent
// about the domain ("" for all) in the last days, per sending server.
func (h *mailAdminHandlers) deliverabilityReports(w http.ResponseWriter, r *http.Request, _ string) {
	n, ok := days(w, r, 30, 365)
	if !ok {
		return
	}
	domain := normalDomain(r.URL.Query().Get("domain"))
	end := h.now()
	start := end.AddDate(0, 0, -n)
	dmarc, err := h.Server.DMARCReports(r.Context(), domain, start, end)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	tls, err := h.Server.TLSReports(r.Context(), domain, start, end)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	dmarcOut := make([]map[string]any, 0, len(dmarc))
	for _, d := range dmarc {
		dmarcOut = append(dmarcOut, map[string]any{"reporter": d.Reporter, "messages": d.Messages, "passed": d.Passed, "failed": d.Failed})
	}
	tlsOut := make([]map[string]any, 0, len(tls))
	for _, t := range tls {
		tlsOut = append(tlsOut, map[string]any{"reporter": t.Reporter, "succeeded": t.Succeeded, "failed": t.Failed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"dmarc": dmarcOut, "tls": tlsOut})
}
