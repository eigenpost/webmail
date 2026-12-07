package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// The conversation index's limits.
const (
	// conversationWindow is how many of a folder's (and of Sent's) newest
	// messages the index starts with.
	conversationWindow = 2000
	// conversationExtend is how many older messages a page past the
	// window's end adds.
	conversationExtend = 500
	// conversationTTL drops an index unused this long.
	conversationTTL = 10 * time.Minute
	// maxConversationMembers is the most members GET .../conversation
	// returns (the newest ones).
	maxConversationMembers   = 200
	defaultConversationLimit = 50
	maxConversationLimit     = 100
)

// ConversationIndexes keeps one index per account and folder. It is
// disposable (a cache is always rebuildable): nothing in it is
// persisted, and every request checks it against the server first.
type ConversationIndexes struct {
	now func() time.Time

	mu      sync.Mutex
	indexes map[conversationKey]*folderIndex
}

type conversationKey struct{ account, folder string }

// folderIndex is one folder's index: its own window and Sent's. lock is
// held by the one request using it (a channel, so waiting honours the
// request's context); lastUsed is guarded by ConversationIndexes.mu.
type folderIndex struct {
	lock     chan struct{}
	lastUsed time.Time

	roles  map[imap.SpecialFolder]string
	folder *indexWindow
	sent   *indexWindow // nil: no Sent folder, or the folder read is Sent
}

// NewConversationIndexes returns an empty set of indexes on the wall clock.
func NewConversationIndexes() *ConversationIndexes {
	return &ConversationIndexes{now: time.Now, indexes: map[conversationKey]*folderIndex{}}
}

// acquire returns account's index of folder, locked for the caller, or the
// context's error while waiting for another request to finish with it.
// Indexes unused for conversationTTL are dropped on the way.
func (c *ConversationIndexes) acquire(ctx context.Context, account, folder string) (*folderIndex, error) {
	c.mu.Lock()
	now := c.now()
	for k, idx := range c.indexes {
		if now.Sub(idx.lastUsed) >= conversationTTL {
			delete(c.indexes, k)
		}
	}
	key := conversationKey{account, folder}
	idx, ok := c.indexes[key]
	if !ok {
		idx = &folderIndex{lock: make(chan struct{}, 1)}
		c.indexes[key] = idx
	}
	idx.lastUsed = now
	c.mu.Unlock()

	select {
	case idx.lock <- struct{}{}:
		return idx, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// release unlocks idx and marks it used now.
func (c *ConversationIndexes) release(idx *folderIndex) {
	c.mu.Lock()
	idx.lastUsed = c.now()
	c.mu.Unlock()
	<-idx.lock
}

// Forget drops every index of accountID (WithAccountChanged).
func (c *ConversationIndexes) Forget(accountID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.indexes {
		if k.account == accountID {
			delete(c.indexes, k)
		}
	}
}

// indexWindow holds the entries of one folder's messages with UIDs from
// floor up: the newest conversationWindow at first, lower as pages extend
// it. New messages are above floor and so always included.
type indexWindow struct {
	name    string
	known   bool
	state   imap.MailboxState
	uids    []uint32 // every UID in the folder, ascending, as last searched
	floor   uint32
	entries map[uint32]conversation.Entry
}

func newIndexWindow(name string) *indexWindow {
	return &indexWindow{name: name, entries: map[uint32]conversation.Entry{}}
}

func (w *indexWindow) reset() {
	*w = *newIndexWindow(w.name)
}

// refresh brings w up to date: nothing when the folder's UIDVALIDITY,
// UIDNEXT and count are unchanged; otherwise one UID SEARCH ALL drops
// expunged messages and the new ones are fetched. A UIDVALIDITY change
// rebuilds the window.
func (w *indexWindow) refresh(ctx context.Context, engine imap.Engine) error {
	for attempt := 0; ; attempt++ {
		err := w.refreshOnce(ctx, engine)
		var stale *imap.ErrUIDValidityChanged
		if err == nil || !errors.As(err, &stale) || attempt == 1 {
			return err
		}
		// The folder was recreated between the SELECT and the reads.
		w.reset()
	}
}

func (w *indexWindow) refreshOnce(ctx context.Context, engine imap.Engine) error {
	st, err := engine.MailboxState(ctx, w.name)
	if err != nil {
		return err
	}
	if w.known && st.UIDValidity != w.state.UIDValidity {
		w.reset()
	}
	if w.known && st == w.state {
		return nil
	}
	uids, err := engine.FolderUIDs(ctx, w.name, st.UIDValidity)
	if err != nil {
		return err
	}
	floor := w.floor
	if !w.known {
		switch {
		case len(uids) > conversationWindow:
			floor = uids[len(uids)-conversationWindow]
		case len(uids) > 0:
			floor = uids[0]
		default:
			floor = st.UIDNext
		}
	}
	present := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		present[uid] = true
	}
	for uid := range w.entries {
		if !present[uid] {
			delete(w.entries, uid)
		}
	}
	var missing []uint32
	for _, uid := range uids {
		if uid >= floor {
			if _, ok := w.entries[uid]; !ok {
				missing = append(missing, uid)
			}
		}
	}
	got, err := engine.ConversationEntries(ctx, w.name, st.UIDValidity, missing)
	if err != nil {
		return err
	}
	for _, e := range got {
		w.entries[e.UID] = e
	}
	w.uids, w.floor, w.state, w.known = uids, floor, st, true
	return nil
}

// complete reports whether w covers the whole folder.
func (w *indexWindow) complete() bool {
	return len(w.uids) == 0 || w.uids[0] >= w.floor
}

// extend adds the conversationExtend messages below the floor.
func (w *indexWindow) extend(ctx context.Context, engine imap.Engine) error {
	end, _ := slices.BinarySearch(w.uids, w.floor)
	start := max(0, end-conversationExtend)
	got, err := engine.ConversationEntries(ctx, w.name, w.state.UIDValidity, w.uids[start:end])
	if err != nil {
		return err
	}
	for _, e := range got {
		w.entries[e.UID] = e
	}
	w.floor = w.uids[start]
	return nil
}

// setFlags records fresh flags for the UIDs in flags.
func (w *indexWindow) setFlags(flags map[uint32][]string) {
	for uid, f := range flags {
		if e, ok := w.entries[uid]; ok {
			e.Flags = f
			w.entries[uid] = e
		}
	}
}

// prepare resolves the account's special folders (once per index) and
// brings the folder's and Sent's windows up to date. refused is true for
// Drafts, Trash and Spam, which are never grouped; nothing else is read
// for them.
func (idx *folderIndex) prepare(ctx context.Context, engine imap.Engine, folder string) (refused bool, err error) {
	if idx.roles == nil {
		roles, err := engine.SpecialFolders(ctx)
		if err != nil {
			return false, err
		}
		idx.roles = roles
		idx.folder = newIndexWindow(folder)
		if sent := roles[imap.SpecialFolderSent]; sent != "" && sent != folder {
			idx.sent = newIndexWindow(sent)
		}
	}
	for _, kind := range []imap.SpecialFolder{imap.SpecialFolderDrafts, imap.SpecialFolderTrash, imap.SpecialFolderJunk} {
		if name := idx.roles[kind]; name != "" && name == folder {
			return true, nil
		}
	}
	if err := idx.folder.refresh(ctx, engine); err != nil {
		return false, err
	}
	if idx.sent != nil {
		if err := idx.sent.refresh(ctx, engine); err != nil {
			return false, err
		}
	}
	return false, nil
}

// entries returns every entry of the folder's and Sent's windows.
func (idx *folderIndex) entries() []conversation.Entry {
	n := len(idx.folder.entries)
	if idx.sent != nil {
		n += len(idx.sent.entries)
	}
	out := make([]conversation.Entry, 0, n)
	for _, e := range idx.folder.entries {
		out = append(out, e)
	}
	if idx.sent != nil {
		for _, e := range idx.sent.entries {
			out = append(out, e)
		}
	}
	return out
}

// window returns the index window holding folder's entries.
func (idx *folderIndex) window(folder string) *indexWindow {
	if idx.sent != nil && folder == idx.sent.name {
		return idx.sent
	}
	return idx.folder
}

// refreshFlags reads the current flags of members into the index and
// returns members with them. known holds flags already read for folder's
// UIDs (the page's summaries); the rest take one FETCH FLAGS per folder.
func (idx *folderIndex) refreshFlags(ctx context.Context, engine imap.Engine, members []conversation.Entry, folder string, known map[uint32][]string) ([]conversation.Entry, error) {
	idx.window(folder).setFlags(known)
	byFolder := map[string][]uint32{}
	for _, m := range members {
		if _, ok := known[m.UID]; ok && m.Folder == folder {
			continue
		}
		byFolder[m.Folder] = append(byFolder[m.Folder], m.UID)
	}
	for folder, uids := range byFolder {
		w := idx.window(folder)
		flags, err := engine.MessageFlags(ctx, folder, w.state.UIDValidity, uids)
		if err != nil {
			return nil, err
		}
		w.setFlags(flags)
	}
	out := make([]conversation.Entry, len(members))
	for i, m := range members {
		if e, ok := idx.window(m.Folder).entries[m.UID]; ok {
			m.Flags = e.Flags
		}
		out[i] = m
	}
	return out, nil
}

// memberRef is one member of a conversation row.
type memberRef struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
}

type conversationRowResponse struct {
	Latest         messageResponse            `json:"latest"`
	Count          int                        `json:"count"`
	Participants   []conversation.Participant `json:"participants"`
	Unread         bool                       `json:"unread"`
	Flagged        bool                       `json:"flagged"`
	Muted          bool                       `json:"muted"`
	HasAttachments bool                       `json:"hasAttachments"`
	Members        []memberRef                `json:"members"`
}

type conversationMemberResponse struct {
	Folder         string           `json:"folder"`
	UID            uint32           `json:"uid"`
	UIDValidity    uint32           `json:"uidValidity"`
	Envelope       envelopeResponse `json:"envelope"`
	Flags          []string         `json:"flags"`
	Snippet        string           `json:"snippet"`
	HasAttachments bool             `json:"hasAttachments"`
	InReplyTo      string           `json:"inReplyTo"`
	MessageID      string           `json:"messageId"`
}

// NewConversationHandlers serves the conversation list and one message's
// conversation. Of the options only WithDraftAuthors, marking a row whose
// latest message is an assistant's draft, and WithMuter apply.
func NewConversationHandlers(service auth.Service, resolve ImapResolver, indexes *ConversationIndexes, opts ...ImapHandlersOption) http.Handler {
	cfg := imapHandlersConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/conversations", handleListConversations(service, resolve, indexes, cfg.draftAuthors, cfg.muter))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation", handleMessageConversation(service, resolve, indexes))
	return mux
}

func handleListConversations(service auth.Service, resolve ImapResolver, indexes *ConversationIndexes, authors DraftAuthors, muter *live.Muter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		limit, ok := parseConversationLimit(w, r)
		if !ok {
			return
		}
		var before *conversation.Cursor
		if v := r.URL.Query().Get("before"); v != "" {
			c, err := conversation.ParseCursor(v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "invalid before cursor", "field": "before"})
				return
			}
			before = &c
		}
		// previews=deferred as GET .../messages.
		var deferPreviews bool
		switch v := r.URL.Query().Get("previews"); v {
		case "", "inline":
		case "deferred":
			deferPreviews = true
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid previews query parameter: want inline or deferred, got " + strconv.Quote(v),
			})
			return
		}
		own, ok := ownedAccountAddresses(w, r, service)
		if !ok {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			ctx := r.Context()
			// The first page is where new mail shows.
			if before == nil {
				muteUnwatched(r, muter, engine, folder)
			}
			idx, err := indexes.acquire(ctx, r.PathValue("accountID"), folder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			defer indexes.release(idx)

			refused, err := idx.prepare(ctx, engine, folder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			if refused {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "folder is listed per message"})
				return
			}
			uidValidity := idx.folder.state.UIDValidity
			if before != nil && before.UIDValidity != 0 && before.UIDValidity != uidValidity {
				writeImapError(w, r, &imap.ErrUIDValidityChanged{Folder: folder, Want: before.UIDValidity, Got: uidValidity})
				return
			}

			var page []conversation.Row
			var more bool
			for {
				rows := conversation.Rows(idx.entries(), folder, own)
				page, more = conversation.Page(rows, before, limit)
				if more || idx.folder.complete() {
					break
				}
				if err := idx.folder.extend(ctx, engine); err != nil {
					writeImapError(w, r, err)
					return
				}
			}

			latestUIDs := make([]uint32, 0, len(page))
			for _, row := range page {
				latestUIDs = append(latestUIDs, row.Latest.UID)
			}
			latest := map[uint32]imap.MessageSummary{}
			latestFlags := map[uint32][]string{}
			if len(latestUIDs) > 0 {
				summaries, v, err := engine.FetchMessagesByUID(ctx, folder, latestUIDs, deferPreviews)
				if err != nil {
					writeImapError(w, r, err)
					return
				}
				if v != uidValidity {
					writeImapError(w, r, &imap.ErrUIDValidityChanged{Folder: folder, Want: uidValidity, Got: v})
					return
				}
				for _, s := range summaries {
					latest[s.UID] = s
					latestFlags[s.UID] = s.Flags
				}
			}

			// Flags come fresh with every page, never from the index: the latest
			// members' from their summaries, the others' by FETCH FLAGS.
			var members []conversation.Entry
			for _, row := range page {
				members = append(members, row.Members...)
			}
			fresh, err := idx.refreshFlags(ctx, engine, members, folder, latestFlags)
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			needMarks := false
			for _, flags := range latestFlags {
				needMarks = needMarks || isDraft(flags)
			}
			marks := loadDraftMarks(r, authors, needMarks)
			out := make([]conversationRowResponse, 0, len(page))
			for _, row := range page {
				updated := fresh[:len(row.Members)]
				fresh = fresh[len(row.Members):]
				summary, ok := latest[row.Latest.UID]
				if !ok {
					// Expunged since the index was read; the next page load
					// drops it.
					continue
				}
				row, _ = conversation.NewRow(updated, folder, own)
				refs := make([]memberRef, 0, len(row.Members))
				for _, m := range row.Members {
					refs = append(refs, memberRef{Folder: m.Folder, UID: m.UID, UIDValidity: m.UIDValidity})
				}
				latestRow := newMessageResponse(summary)
				latestRow.MadeBy = marks.madeBy(folder, uidValidity, summary.UID)
				out = append(out, conversationRowResponse{
					Latest:         latestRow,
					Count:          row.Count,
					Participants:   row.Participants,
					Unread:         row.Unread,
					Flagged:        row.Flagged,
					Muted:          row.Muted,
					HasAttachments: row.HasAttachments,
					Members:        refs,
				})
			}

			body := map[string]any{"uidValidity": uidValidity, "conversations": out}
			if more && len(page) > 0 {
				body["nextBefore"] = conversation.CursorAfter(page[len(page)-1], uidValidity).String()
			}
			writeJSON(w, http.StatusOK, body)
		})
	}
}

func handleMessageConversation(service auth.Service, resolve ImapResolver, indexes *ConversationIndexes) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		var want uint32
		if v := r.URL.Query().Get("v"); v != "" {
			n, err := strconv.ParseUint(v, 10, 32)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "invalid v query parameter: " + strconv.Quote(v)})
				return
			}
			want = uint32(n)
		}
		if _, ok := ownedAccountAddresses(w, r, service); !ok {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			ctx := r.Context()
			idx, err := indexes.acquire(ctx, r.PathValue("accountID"), folder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			defer indexes.release(idx)

			refused, err := idx.prepare(ctx, engine, folder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			var uidValidity uint32
			var known []conversation.Entry
			if refused {
				// Drafts, Trash and Spam are never grouped: the message alone.
				st, err := engine.MailboxState(ctx, folder)
				if err != nil {
					writeImapError(w, r, err)
					return
				}
				uidValidity = st.UIDValidity
			} else {
				uidValidity = idx.folder.state.UIDValidity
				known = idx.entries()
			}
			if want != 0 && want != uidValidity {
				writeImapError(w, r, &imap.ErrUIDValidityChanged{Folder: folder, Want: want, Got: uidValidity})
				return
			}

			if refused || !slices.ContainsFunc(known, func(e conversation.Entry) bool { return e.Folder == folder && e.UID == uid }) {
				// Below the window (or not indexed): read the message itself.
				got, err := engine.ConversationEntries(ctx, folder, uidValidity, []uint32{uid})
				if err != nil {
					writeImapError(w, r, err)
					return
				}
				if len(got) == 0 {
					writeImapError(w, r, &imap.ErrNotFound{Folder: folder, UID: uid})
					return
				}
				known = append(known, got...)
			}
			members := conversation.Of(known, folder, uid)
			truncated := len(members) > maxConversationMembers
			if truncated {
				members = members[len(members)-maxConversationMembers:]
			}

			summaries, err := memberSummaries(ctx, engine, members)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := make([]conversationMemberResponse, 0, len(members))
			for _, m := range members {
				s, ok := summaries[memberRef{Folder: m.Folder, UID: m.UID}]
				if !ok {
					continue // expunged meanwhile
				}
				msg := newMessageResponse(s)
				out = append(out, conversationMemberResponse{
					Folder:         m.Folder,
					UID:            m.UID,
					UIDValidity:    m.UIDValidity,
					Envelope:       msg.Envelope,
					Flags:          msg.Flags,
					Snippet:        msg.Snippet,
					HasAttachments: msg.HasAttachments,
					InReplyTo:      bracketIDs(m.InReplyTo),
					MessageID:      bracketIDs([]string{m.MessageID}),
				})
			}
			body := map[string]any{"members": out}
			if truncated {
				body["truncated"] = true
			}
			writeJSON(w, http.StatusOK, body)
		})
	}
}

// memberSummaries fetches the list summaries (fresh flags, preview) of
// members, at most imap.MaxFetchUIDs per FETCH, keyed by folder and UID
// (memberRef without UIDVALIDITY).
func memberSummaries(ctx context.Context, engine imap.Engine, members []conversation.Entry) (map[memberRef]imap.MessageSummary, error) {
	byFolder := map[string][]uint32{}
	validity := map[string]uint32{}
	var folders []string
	for _, m := range members {
		if _, ok := byFolder[m.Folder]; !ok {
			folders = append(folders, m.Folder)
		}
		byFolder[m.Folder] = append(byFolder[m.Folder], m.UID)
		validity[m.Folder] = m.UIDValidity
	}
	out := map[memberRef]imap.MessageSummary{}
	for _, folder := range folders {
		for chunk := range slices.Chunk(byFolder[folder], imap.MaxFetchUIDs) {
			summaries, v, err := engine.FetchMessagesByUID(ctx, folder, chunk, false)
			if err != nil {
				return nil, err
			}
			if v != validity[folder] {
				return nil, &imap.ErrUIDValidityChanged{Folder: folder, Want: validity[folder], Got: v}
			}
			for _, s := range summaries {
				out[memberRef{Folder: folder, UID: s.UID}] = s
			}
		}
	}
	return out, nil
}

// bracketIDs renders ids as "<a> <b>", "" for none.
func bracketIDs(ids []string) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = conversation.NormalizeID(id); id != "" {
			parts = append(parts, "<"+id+">")
		}
	}
	return strings.Join(parts, " ")
}

// parseConversationLimit reads limit: absent gives
// defaultConversationLimit; otherwise an integer from 1 to
// maxConversationLimit, else 400 invalid_request with field limit.
func parseConversationLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultConversationLimit, true
	}
	limit, err := strconv.Atoi(v)
	if err != nil || limit < 1 || limit > maxConversationLimit {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "limit must be an integer from 1 to " + strconv.Itoa(maxConversationLimit),
			"field":   "limit",
		})
		return 0, false
	}
	return limit, true
}

// ownedAccountAddresses checks that the caller owns {accountID} (401 or
// 404 written otherwise) and returns the caller's own addresses, lower-cased:
// every account's address, else its IMAP username when that is an address
// (the same rule compose uses to tell the user's own addresses).
func ownedAccountAddresses(w http.ResponseWriter, r *http.Request, service auth.Service) (map[string]bool, bool) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return nil, false
	}
	accounts, err := service.ListAccounts(r.Context(), user.ID)
	if err != nil {
		writeInternalError(w, r, err)
		return nil, false
	}
	accountID := r.PathValue("accountID")
	if !slices.ContainsFunc(accounts, func(a auth.AccountSummary) bool { return a.ID == accountID }) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "account not found"})
		return nil, false
	}
	if user.SignInAddress == nil && hasPrimary(accounts) {
		stored, err := service.GetUser(r.Context(), user.ID)
		if err != nil {
			writeInternalError(w, r, err)
			return nil, false
		}
		user.SignInAddress = stored.SignInAddress
	}
	return OwnAddresses(user, accounts), true
}
