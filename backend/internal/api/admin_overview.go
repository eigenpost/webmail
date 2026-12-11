package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// signInBurst is how many failed sign-ins in the last hour Overview flags.
const signInBurst = 20

// attention is one thing Overview says needs looking at.
type attention struct {
	Kind   string `json:"kind"`
	Target any    `json:"target"`
	Count  any    `json:"count"`
}

// overview answers the counts and what needs attention. Nothing here waits
// on DNS: domains and blocklists are their last results, and those that are
// stale are looked up in the background for the next time.
func (h *mailAdminHandlers) overview(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	domains, err := h.Server.Domains(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	items := []attention{}
	var mailboxes []string
	aliases := 0
	names := make([]string, 0, len(domains))
	for _, d := range domains {
		names = append(names, d.Name)
		localparts, domainAliases, err := h.Server.DomainLocalparts(ctx, d.Name)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		own, err := h.mailboxesOf(ctx, d.Name, localparts)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		for _, account := range own {
			if !slices.Contains(mailboxes, account) {
				mailboxes = append(mailboxes, account)
			}
		}
		for lp := range domainAliases {
			if lp != mailadmin.Postmaster && lp != mailadmin.Abuse {
				aliases++
			}
		}
		switch last, ok := h.checks.last(d.Name); {
		case !ok:
			items = append(items, attention{Kind: "domain_unchecked", Target: d.Name})
		case !ready(last.value):
			items = append(items, attention{Kind: "domain_not_ready", Target: d.Name, Count: failingAreas(last.value)})
		}
	}
	h.checks.refreshStale(names...)

	queue, err := h.Server.Queue(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	failing := 0
	for _, q := range queue {
		if q.LastError != "" {
			failing++
		}
	}
	if failing > 0 {
		items = append(items, attention{Kind: "queue_failing", Count: failing})
	}

	if last, ok := h.blocklists.last(""); ok {
		var listed []string
		for _, b := range last.value {
			if b.Listed && !slices.Contains(listed, b.List) {
				listed = append(listed, b.List)
				items = append(items, attention{Kind: "blocklisted", Target: b.List})
			}
		}
	}
	h.blocklists.refreshStale("")

	found, err := h.Server.SignIns(ctx, "", signInsRead)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if failed := failedSince(signIns(found), h.now().Add(-time.Hour)); failed >= signInBurst {
		items = append(items, attention{Kind: "sign_in_failures", Count: failed})
	}

	users, err := h.Auth.ListUsers(ctx, adminID)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	administrators := 0
	for _, u := range users {
		if u.IsAdministrator {
			administrators++
		}
	}
	version, err := h.Server.Version(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts": map[string]int{
			"domains": len(domains), "mailboxes": len(mailboxes), "aliases": aliases,
			"administrators": administrators, "queued": len(queue),
		},
		"attention": items,
		"version":   version,
	})
}

// failedSince counts the failed sign-ins last seen since then. mox groups
// alike attempts, so a group counts whole when its last attempt is recent.
func failedSince(found []mailadmin.MoxSignIn, since time.Time) int64 {
	var n int64
	for _, in := range found {
		if signInFailed(in) && !in.Last.Before(since) {
			n += in.Count
		}
	}
	return n
}
