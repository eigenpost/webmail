package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// A domain's DKIM keys. The install publishes two, one signing and one
// spare, so rotating never waits on DNS: the spare, whose record is already
// out, starts signing, a new spare is made to be published at leisure, and
// the old key stays a week for mail still on its way before it is removed.

// DKIMKeyStore keeps what Eigenpost remembers of DKIM keys, which mox keeps no
// dates for; *mailadmin.PostgresDKIM is one.
type DKIMKeyStore interface {
	DKIMKeyDates(ctx context.Context, domain string) (map[string]mailadmin.DKIMKeyDates, error)
	SaveDKIMKeyDates(ctx context.Context, key mailadmin.DKIMKeyRef, dates mailadmin.DKIMKeyDates) error
	// DeleteDKIMKeyDates forgets one key's dates, or with an empty selector
	// all the domain's.
	DeleteDKIMKeyDates(ctx context.Context, key mailadmin.DKIMKeyRef) error
	DueDKIMRemovals(ctx context.Context, now time.Time) ([]mailadmin.DKIMKeyRef, error)
}

// dkimRetireAfter is how long a key that stopped signing is kept: mail
// signed with it may sit in queues and be checked for days after.
const dkimRetireAfter = 7 * 24 * time.Hour

// dkimKeys serialises changes to DKIM keys, so two rotations at once don't
// both sign with the spare and each make another.
type dkimKeys struct {
	store DKIMKeyStore
	mu    sync.Mutex
}

// dkimKeyAnswer is one key as the API shows it.
type dkimKeyAnswer struct {
	Selector  string  `json:"selector"`
	Signing   bool    `json:"signing"`
	Record    string  `json:"record"`
	Published *bool   `json:"published"`
	RemoveAt  *string `json:"removeAt"`
}

func (h *mailAdminHandlers) getDKIM(w http.ResponseWriter, r *http.Request, _ string) {
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	// Published comes from the last check only; a stale one is checked again
	// in the background for the next look.
	h.checks.refreshStale(domain)
	h.answerDKIM(w, r, domain)
}

// answerDKIM writes the domain's keys.
func (h *mailAdminHandlers) answerDKIM(w http.ResponseWriter, r *http.Request, domain string) {
	keys, err := h.dkimKeyAnswers(r.Context(), domain)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *mailAdminHandlers) dkimKeyAnswers(ctx context.Context, domain string) ([]dkimKeyAnswer, error) {
	conf, err := h.Server.DomainConfig(ctx, domain)
	if err != nil {
		return nil, err
	}
	dates, err := h.dkim.store.DKIMKeyDates(ctx, domain)
	if err != nil {
		return nil, err
	}
	records, err := h.records.get(ctx, domain, false)
	if err != nil {
		return nil, err
	}
	check, checked := h.checks.last(domain)
	out := make([]dkimKeyAnswer, 0, len(conf.DKIMKeys))
	for _, key := range conf.DKIMKeys {
		d := dates[key.Selector]
		answer := dkimKeyAnswer{Selector: key.Selector, Signing: key.Signing, Record: dkimRecord(records.value, key.Selector)}
		if checked {
			answer.Published = dkimPublished(check, key.Selector, d.Added)
		}
		if !d.RemoveAt.IsZero() {
			at := d.RemoveAt.UTC().Format(time.RFC3339)
			answer.RemoveAt = &at
		}
		out = append(out, answer)
	}
	return out, nil
}

// dkimRecord is the domain's DNS record for selector's key, as the records
// route shows it, "" when mox lists none.
func dkimRecord(records []string, selector string) string {
	prefix := strings.ToLower(selector) + "._domainkey."
	for _, line := range records {
		if strings.HasPrefix(strings.ToLower(line), prefix) {
			return line
		}
	}
	return ""
}

// dkimPublished reports whether the check saw selector's record: mox names
// each selector whose record is missing, unreadable or for another key in its
// DKIM errors. A check from before the key was made can't have seen it; nil
// when the check has no DKIM verdict.
func dkimPublished(check fetched[[]mailadmin.MoxCheck], selector string, added time.Time) *bool {
	i := slices.IndexFunc(check.value, func(c mailadmin.MoxCheck) bool { return c.Area == "DKIM" })
	if i < 0 {
		return nil
	}
	seen := added.IsZero() || check.at.After(added)
	quoted := strconv.Quote(selector)
	for _, e := range check.value[i].Errors {
		if strings.Contains(e, quoted) {
			seen = false
		}
	}
	return &seen
}

// rotateDKIM signs with the spare key once its record is seen, then makes a
// new spare and sets the old key's removal. Without a spare it makes one and
// answers as for an unpublished spare.
func (h *mailAdminHandlers) rotateDKIM(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	h.dkim.mu.Lock()
	defer h.dkim.mu.Unlock()
	conf, err := h.Server.DomainConfig(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	dates, err := h.dkim.store.DKIMKeyDates(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	var signing, spares []string
	for _, key := range conf.DKIMKeys {
		switch {
		case key.Signing:
			signing = append(signing, key.Selector)
		case dates[key.Selector].RemoveAt.IsZero():
			spares = append(spares, key.Selector)
		}
	}
	if len(spares) == 0 {
		spare, err := h.addDKIMSpare(ctx, domain, conf.DKIMKeys)
		if err != nil {
			writeMailServerRefusal(w, r, "", err)
			return
		}
		audit(r, h.Activity, adminID, "dkim.rotate", domain, "spareAdded", spare)
		h.spareNotPublished(w, r, domain, spare)
		return
	}
	check, checked := h.checks.last(domain)
	next := ""
	for _, s := range spares {
		if checked {
			if published := dkimPublished(check, s, dates[s].Added); published != nil && *published {
				next = s
				break
			}
		}
	}
	if next == "" {
		// The newest spare is the one the administrator was last shown.
		h.spareNotPublished(w, r, domain, spares[len(spares)-1])
		return
	}
	if err := h.Server.DKIMSign(ctx, domain, []string{next}); err != nil {
		writeMailServerRefusal(w, r, "", err)
		return
	}
	removeAt := h.now().Add(dkimRetireAfter)
	for _, old := range signing {
		d := dates[old]
		d.RemoveAt = removeAt
		if err := h.dkim.store.SaveDKIMKeyDates(ctx, mailadmin.DKIMKeyRef{Domain: domain, Selector: old}, d); err != nil {
			// The domain signs with the new key already; the old one would
			// only be left in place, and shows as a spare until removed.
			writeMailAdminError(w, r, err)
			return
		}
	}
	spare, err := h.addDKIMSpare(ctx, domain, conf.DKIMKeys)
	if err != nil {
		writeMailServerRefusal(w, r, "", err)
		return
	}
	audit(r, h.Activity, adminID, "dkim.rotate", domain, "signing", next, "spareAdded", spare, "retiring", strings.Join(signing, ","))
	h.answerDKIM(w, r, domain)
}

// addDKIMSpare makes a new key that doesn't sign, remembers when, and
// returns its selector.
func (h *mailAdminHandlers) addDKIMSpare(ctx context.Context, domain string, keys []mailadmin.MoxDKIMKey) (string, error) {
	now := h.now()
	selector := nextDKIMSelector(now.Year(), keys)
	if err := h.Server.DKIMAdd(ctx, domain, selector); err != nil {
		return "", err
	}
	if err := h.dkim.store.SaveDKIMKeyDates(ctx, mailadmin.DKIMKeyRef{Domain: domain, Selector: selector}, mailadmin.DKIMKeyDates{Added: now}); err != nil {
		// Without the date, a check from before the key was made could pass
		// it as published; that is worse than a refused request.
		if rmErr := h.Server.DKIMRemove(context.WithoutCancel(ctx), domain, selector); rmErr != nil {
			slog.Default().WarnContext(ctx, "admin: removing a DKIM key whose date couldn't be kept failed", "domain", domain, "selector", selector, "error", rmErr)
		}
		return "", err
	}
	h.forgetRecords(ctx, domain)
	return selector, nil
}

// forgetRecords drops the domain's records after its keys changed, so the
// next look fetches them with the new key's.
func (h *mailAdminHandlers) forgetRecords(ctx context.Context, domain string) {
	if err := h.records.forget(ctx, domain); err != nil {
		slog.Default().WarnContext(ctx, "admin: forgetting the domain's records failed", "domain", domain, "error", err)
	}
}

// spareNotPublished answers 409 with the record to publish for spare.
func (h *mailAdminHandlers) spareNotPublished(w http.ResponseWriter, r *http.Request, domain, spare string) {
	records, err := h.records.get(r.Context(), domain, false)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": "spare_not_published", "message": "Publish the spare key's record first.",
		"record": dkimRecord(records.value, spare),
	})
}

// nextDKIMSelector names a new key as the install does, the year and a
// letter: the letter after the last of the year's keys, so names keep their
// order. After z come aa, ab and so on. A removed key's name may come back;
// its old record then shows as not matching until replaced.
func nextDKIMSelector(year int, keys []mailadmin.MoxDKIMKey) string {
	prefix := strconv.Itoa(year)
	next := 0
	for _, key := range keys {
		suffix, ok := strings.CutPrefix(key.Selector, prefix)
		if !ok {
			continue
		}
		if n, ok := letterIndex(suffix); ok && n+1 > next {
			next = n + 1
		}
	}
	return prefix + letters(next)
}

// letters is n counted in lower case letters: 0 a, 25 z, 26 aa.
func letters(n int) string {
	var out []byte
	for n++; n > 0; n = (n - 1) / 26 {
		out = append([]byte{byte('a' + (n-1)%26)}, out...)
	}
	return string(out)
}

// letterIndex is the inverse of letters, false for anything else.
func letterIndex(s string) (int, bool) {
	if s == "" || len(s) > 4 {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < 'a' || c > 'z' {
			return 0, false
		}
		n = n*26 + int(c-'a') + 1
	}
	return n - 1, true
}

// removeDKIM removes one of the domain's keys, never the signing one.
func (h *mailAdminHandlers) removeDKIM(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	selector := strings.ToLower(strings.TrimSpace(r.PathValue("selector")))
	if domain == "" || selector == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	h.dkim.mu.Lock()
	defer h.dkim.mu.Unlock()
	conf, err := h.Server.DomainConfig(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	i := slices.IndexFunc(conf.DKIMKeys, func(k mailadmin.MoxDKIMKey) bool { return k.Selector == selector })
	if i < 0 {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	// mox would remove it and sign with nothing.
	if conf.DKIMKeys[i].Signing {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "signing_key", "message": "Signing with this key."})
		return
	}
	if err := h.Server.DKIMRemove(ctx, domain, selector); err != nil {
		writeMailServerRefusal(w, r, "", err)
		return
	}
	h.forgetRecords(ctx, domain)
	if err := h.dkim.store.DeleteDKIMKeyDates(context.WithoutCancel(ctx), mailadmin.DKIMKeyRef{Domain: domain, Selector: selector}); err != nil {
		// The key is gone; the daily job finds it gone and drops the row.
		slog.Default().WarnContext(ctx, "admin: forgetting a removed DKIM key's dates failed", "domain", domain, "selector", selector, "error", err)
	}
	audit(r, h.Activity, adminID, "dkim.remove", domain, "selector", selector)
	w.WriteHeader(http.StatusNoContent)
}

// forgetDKIM drops a removed domain's key dates, so keys of the same names
// made if it is added again aren't removed on the old dates.
func (h *mailAdminHandlers) forgetDKIM(ctx context.Context, domain string) {
	if err := h.dkim.store.DeleteDKIMKeyDates(ctx, mailadmin.DKIMKeyRef{Domain: domain}); err != nil {
		slog.Default().WarnContext(ctx, "admin: forgetting the removed domain's DKIM key dates failed", "domain", domain, "error", err)
	}
}

// DKIMRetirement removes the bundled server's DKIM keys whose week after
// they stopped signing has passed.
type DKIMRetirement struct {
	Server *mailadmin.Mox
	Store  DKIMKeyStore
}

// RemoveDueKeys removes each key due by now and says how many it removed. A
// key that signs again meanwhile is kept, and one already gone forgotten.
// It goes on past a failing key, returning the first error, so one domain
// doesn't hold up the others; the failed ones are tried again next time.
func (d DKIMRetirement) RemoveDueKeys(ctx context.Context, now time.Time) (int64, error) {
	due, err := d.Store.DueDKIMRemovals(ctx, now)
	if err != nil {
		return 0, err
	}
	var removed int64
	var first error
	for _, key := range due {
		did, err := d.removeDue(ctx, key)
		if did {
			removed++
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return removed, first
}

func (d DKIMRetirement) removeDue(ctx context.Context, key mailadmin.DKIMKeyRef) (bool, error) {
	conf, err := d.Server.DomainConfig(ctx, key.Domain)
	if err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
		return false, err
	}
	removed := false
	i := slices.IndexFunc(conf.DKIMKeys, func(k mailadmin.MoxDKIMKey) bool { return k.Selector == key.Selector })
	if i >= 0 && !conf.DKIMKeys[i].Signing {
		if err := d.Server.DKIMRemove(ctx, key.Domain, key.Selector); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			return false, err
		}
		removed = true
		slog.Default().InfoContext(ctx, "admin: removed a DKIM key that stopped signing a week ago", "domain", key.Domain, "selector", key.Selector)
	}
	return removed, d.Store.DeleteDKIMKeyDates(ctx, key)
}

// memoryDKIMKeys keeps DKIM key dates in memory, for handlers given no store.
type memoryDKIMKeys struct {
	mu    sync.Mutex
	dates map[mailadmin.DKIMKeyRef]mailadmin.DKIMKeyDates
}

func (m *memoryDKIMKeys) DKIMKeyDates(_ context.Context, domain string) (map[string]mailadmin.DKIMKeyDates, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]mailadmin.DKIMKeyDates{}
	for k, d := range m.dates {
		if k.Domain == domain {
			out[k.Selector] = d
		}
	}
	return out, nil
}

func (m *memoryDKIMKeys) SaveDKIMKeyDates(_ context.Context, key mailadmin.DKIMKeyRef, dates mailadmin.DKIMKeyDates) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dates == nil {
		m.dates = map[mailadmin.DKIMKeyRef]mailadmin.DKIMKeyDates{}
	}
	m.dates[key] = dates
	return nil
}

func (m *memoryDKIMKeys) DeleteDKIMKeyDates(_ context.Context, key mailadmin.DKIMKeyRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.dates {
		if k.Domain == key.Domain && (key.Selector == "" || k.Selector == key.Selector) {
			delete(m.dates, k)
		}
	}
	return nil
}

func (m *memoryDKIMKeys) DueDKIMRemovals(_ context.Context, now time.Time) ([]mailadmin.DKIMKeyRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []mailadmin.DKIMKeyRef
	for k, d := range m.dates {
		if !d.RemoveAt.IsZero() && !d.RemoveAt.After(now) {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b mailadmin.DKIMKeyRef) int {
		return strings.Compare(a.Domain+" "+a.Selector, b.Domain+" "+b.Selector)
	})
	return out, nil
}
