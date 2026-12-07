package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// ImapHandlersOption configures NewImapHandlers.
type ImapHandlersOption func(*imapHandlersConfig)

type imapHandlersConfig struct {
	// previewParallelism says how many engines POST .../previews may use at
	// once for an account; nil means one.
	previewParallelism func(accountID string) int
	// authservFor names the server whose sender verdicts count for an account; nil means none do.
	authservFor func(r *http.Request, accountID string) string
	// draftAuthors marks the drafts assistants wrote; nil marks none.
	draftAuthors DraftAuthors
	// muter mutes, as a list loads, replies to muted conversations that
	// arrived while nothing watched the account; nil mutes none.
	muter *live.Muter
	// bundled names each bundled account's Rejects folder in the folder
	// list; nil names none.
	bundled *BundledMailboxes
	// calendars places the invitations messages carry; nil gives none.
	calendars CalendarOpener
}

// WithAuthservID lets message structures report senderVerified, against the name for(r, accountID)
// gives the account's server.
func WithAuthservID(for_ func(r *http.Request, accountID string) string) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.authservFor = for_
	}
}

// WithPreviewParallelism lets POST .../previews fetch with up to
// n(accountID) engines at once, each from its own resolve call. Use it only
// when resolve lends kept-open connections (the IMAP pool): with
// a connection per request, each extra engine would pay for its own connect
// and login. Results below 1 mean 1.
func WithPreviewParallelism(n func(accountID string) int) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.previewParallelism = n
	}
}

// previewsRequest is POST .../previews' body.
type previewsRequest struct {
	UIDs []uint32 `json:"uids"`
}

// handleFetchPreviews serves POST /api/v1/accounts/{accountID}/folders/
// {folder}/previews: the preview text of up to imap.MaxPreviewUIDs messages,
// the second half of a list fetched with previews=deferred. Fetching
// previews of uncached mail is slow per message
// on Gmail, not per connection, so the UIDs are split over up to
// parallelism engines.
func handleFetchPreviews(resolve ImapResolver, parallelism func(accountID string) int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		var req previewsRequest
		if !decodeJSON(w, r, &req, badRequestBody) {
			return
		}
		if len(req.UIDs) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uids must hold between 1 and " + strconv.Itoa(imap.MaxPreviewUIDs) + " UIDs",
			})
			return
		}
		if len(req.UIDs) > imap.MaxPreviewUIDs {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":   "batch_too_large",
				"message": "uids must hold at most " + strconv.Itoa(imap.MaxPreviewUIDs) + " UIDs",
			})
			return
		}

		n := 1
		if parallelism != nil {
			n = parallelism(accountID)
		}
		previews, err := fetchPreviewsParallel(r.Context(), resolve, accountID, folder, req.UIDs, n)
		if err != nil {
			writeImapError(w, r, err)
			return
		}
		out := make(map[string]string, len(previews))
		for uid, snippet := range previews {
			out[strconv.FormatUint(uint64(uid), 10)] = snippet
		}
		writeJSON(w, http.StatusOK, map[string]any{"previews": out})
	}
}

// fetchPreviewsParallel splits uids into up to parallelism chunks and
// fetches each on its own engine. The first error cancels the rest and is
// returned.
func fetchPreviewsParallel(ctx context.Context, resolve ImapResolver, accountID, folder string, uids []uint32, parallelism int) (map[uint32]string, error) {
	n := min(max(parallelism, 1), len(uids))
	size := (len(uids) + n - 1) / n

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		out      = make(map[uint32]string, len(uids))
	)
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
	}
	for start := 0; start < len(uids); start += size {
		chunk := uids[start:min(start+size, len(uids))]
		wg.Add(1)
		go func() {
			defer wg.Done()
			engine, err := resolve(ctx, accountID)
			if err != nil {
				fail(err)
				return
			}
			defer closeEngine(ctx, engine)
			got, err := engine.FetchPreviews(ctx, folder, chunk)
			if err != nil {
				fail(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for uid, snippet := range got {
				out[uid] = snippet
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// PreviewPool is the part of the IMAP pool PoolPreviewParallelism uses.
type PreviewPool interface {
	Stats(accountID string) (idle, inUse, watching int)
	Config() pool.Config
	Warm(accountID string, n int)
}

// PoolPreviewParallelism sizes a previews fetch from the pool: the
// account's idle sessions (at least one), at most the per-account limit
// minus one (a session stays free for a live-update watch). It never makes
// the request wait on a login: it asks the pool to open more sessions in
// the background for the next request instead. A cold pool so costs the
// first page no more than a connection per request did,
// and later pages fetch in parallel.
func PoolPreviewParallelism(p PreviewPool) func(accountID string) int {
	return func(accountID string) int {
		limit := p.Config().PerAccount - 1
		idle, _, _ := p.Stats(accountID)
		p.Warm(accountID, limit)
		return min(max(idle, 1), limit)
	}
}
