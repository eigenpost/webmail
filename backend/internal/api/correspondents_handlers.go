package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/imap"
)

// Correspondent sources and limits (specs/021 contracts/compose-api.md).
const (
	correspondentsPerFolder = 500
	maxCorrespondents       = 1000
	correspondentsTTL       = 10 * time.Minute
)

// correspondent is one entry of GET .../correspondents.
type correspondent struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Sent     int    `json:"sent"`
	Received int    `json:"received"`
}

// CorrespondentsCache keeps each account's computed list for
// correspondentsTTL. It is disposable (constitution: caches are
// rebuildable): nothing in it is persisted. Forget drops an account's
// entry when the account changes or is removed.
type CorrespondentsCache struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]correspondentsEntry
}

type correspondentsEntry struct {
	built time.Time
	list  []correspondent
}

// NewCorrespondentsCache returns an empty cache on the wall clock.
func NewCorrespondentsCache() *CorrespondentsCache {
	return &CorrespondentsCache{now: time.Now, entries: map[string]correspondentsEntry{}}
}

func (c *CorrespondentsCache) get(accountID string) ([]correspondent, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[accountID]
	if !ok || c.now().Sub(e.built) >= correspondentsTTL {
		delete(c.entries, accountID)
		return nil, false
	}
	return e.list, true
}

func (c *CorrespondentsCache) put(accountID string, list []correspondent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[accountID] = correspondentsEntry{built: c.now(), list: list}
}

// Forget drops accountID's entry.
func (c *CorrespondentsCache) Forget(accountID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, accountID)
}

// NewCorrespondentsHandlers serves GET /api/v1/accounts/{accountID}/
// correspondents (specs/021 research.md R8).
func NewCorrespondentsHandlers(service auth.Service, resolve ImapResolver, cache *CorrespondentsCache) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/correspondents", handleCorrespondents(service, resolve, cache))
	return mux
}

func handleCorrespondents(service auth.Service, resolve ImapResolver, cache *CorrespondentsCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		accountID := r.PathValue("accountID")

		// Ownership comes first, so a cached list is never served for an
		// account the caller doesn't own.
		accounts, err := service.ListAccounts(r.Context(), user.ID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if !slices.ContainsFunc(accounts, func(a auth.AccountSummary) bool { return a.ID == accountID }) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "account not found"})
			return
		}
		if list, ok := cache.get(accountID); ok {
			writeJSON(w, http.StatusOK, map[string]any{"correspondents": list})
			return
		}

		if user.SignInAddress == nil && hasPrimary(accounts) {
			stored, err := service.GetUser(r.Context(), user.ID)
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			user.SignInAddress = stored.SignInAddress
		}
		own := map[string]bool{}
		for _, a := range accounts {
			if addr := accountAddress(user, a); addr != "" {
				own[addr] = true
			} else if strings.Contains(a.IMAPUsername, "@") {
				own[strings.ToLower(a.IMAPUsername)] = true
			}
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			var sent []imap.EnvelopeAddresses
			sentFolder, err := engine.ResolveSpecialFolder(r.Context(), imap.SpecialFolderSent)
			var unsupported *imap.ErrUnsupported
			switch {
			case errors.As(err, &unsupported):
				// No Sent folder: every sent count is 0, nothing is created.
			case err != nil:
				writeImapError(w, r, err)
				return
			default:
				if sent, err = engine.RecentEnvelopes(r.Context(), sentFolder, correspondentsPerFolder); err != nil {
					writeImapError(w, r, err)
					return
				}
			}
			inbox, err := engine.RecentEnvelopes(r.Context(), "INBOX", correspondentsPerFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			list := countCorrespondents(sent, inbox, own)
			cache.put(accountID, list)
			writeJSON(w, http.StatusOK, map[string]any{"correspondents": list})
		})
	}
}

// countCorrespondents counts To/Cc/Bcc of sent and From of inbox per
// lower-cased address, keeping the newest non-empty name (both lists are
// newest first), leaving out own addresses and anything without "@", and
// orders by sent, then received, then address, at most maxCorrespondents.
func countCorrespondents(sent, inbox []imap.EnvelopeAddresses, own map[string]bool) []correspondent {
	byAddress := map[string]*correspondent{}
	note := func(a imap.Address) *correspondent {
		email := strings.ToLower(a.Email())
		if email == "" || own[email] {
			return nil
		}
		c, ok := byAddress[email]
		if !ok {
			c = &correspondent{Address: email}
			byAddress[email] = c
		}
		if c.Name == "" {
			c.Name = strings.TrimSpace(a.Name)
		}
		return c
	}
	for _, m := range sent {
		for _, list := range [][]imap.Address{m.To, m.Cc, m.Bcc} {
			for _, a := range list {
				if c := note(a); c != nil {
					c.Sent++
				}
			}
		}
	}
	for _, m := range inbox {
		for _, a := range m.From {
			if c := note(a); c != nil {
				c.Received++
			}
		}
	}

	out := make([]correspondent, 0, len(byAddress))
	for _, c := range byAddress {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b correspondent) int {
		return cmp.Or(cmp.Compare(b.Sent, a.Sent), cmp.Compare(b.Received, a.Received), strings.Compare(a.Address, b.Address))
	})
	if len(out) > maxCorrespondents {
		out = out[:maxCorrespondents]
	}
	return out
}
