package live

import (
	"context"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// movedFor is how long a moved message is remembered: long enough for the
// notifier's next round, or a stream that reconnects soon after, to read it.
const movedFor = 15 * time.Minute

type movedKey struct {
	accountID   string
	folder      string
	uidValidity uint32
	uid         uint32
}

// movedIn remembers the messages the person moved into a folder from here,
// by their new UID, until movedFor has passed.
type movedIn struct {
	mu    sync.Mutex
	until map[movedKey]time.Time
}

func (m *movedIn) add(now time.Time, accountID, folder string, uidValidity uint32, uids []uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.until == nil {
		m.until = make(map[movedKey]time.Time)
	}
	for key, until := range m.until {
		if !now.Before(until) {
			delete(m.until, key)
		}
	}
	for _, uid := range uids {
		m.until[movedKey{accountID, folder, uidValidity, uid}] = now.Add(movedFor)
	}
}

func (m *movedIn) has(now time.Time, accountID, folder string, uidValidity, uid uint32) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.until[movedKey{accountID, folder, uidValidity, uid}]
	return ok && now.Before(until)
}

// MovedIn records that the person moved messages into folder from here (an
// Undo, Not spam, a restore from Trash), arriving under uids. They are no
// news: a message put back in the Inbox must not be announced as new mail,
// which a rise in UIDNEXT alone can't tell apart.
func (h *Hub) MovedIn(accountID, folder string, uidValidity uint32, uids []uint32) {
	if h == nil || len(uids) == 0 || uidValidity == 0 {
		return
	}
	h.moved.add(h.now(), accountID, folder, uidValidity, uids)
}

func (h *Hub) wasMovedIn(accountID, folder string, uidValidity, uid uint32) bool {
	return h.moved.has(h.now(), accountID, folder, uidValidity, uid)
}

// RecordMoves wraps engine so the moves it makes for accountID are told to
// h (MovedIn). With no hub it returns engine as it is.
func RecordMoves(engine imap.Engine, h *Hub, accountID string) imap.Engine {
	if h == nil || engine == nil {
		return engine
	}
	return &recordingEngine{Engine: engine, hub: h, accountID: accountID}
}

type recordingEngine struct {
	imap.Engine
	hub       *Hub
	accountID string
}

func (e *recordingEngine) Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	dest, err := e.Engine.Move(ctx, folder, uid, uidValidity, destFolder)
	if err == nil && dest.Known {
		e.hub.MovedIn(e.accountID, destFolder, dest.UIDValidity, []uint32{dest.UID})
	}
	return dest, err
}

func (e *recordingEngine) BulkMove(ctx context.Context, targets []imap.BulkTarget, destFolder string) []imap.BulkResult {
	results := e.Engine.BulkMove(ctx, targets, destFolder)
	e.record(destFolder, results)
	return results
}

func (e *recordingEngine) BulkSpam(ctx context.Context, targets []imap.BulkTarget, spam bool, destFolder string) []imap.BulkResult {
	results := e.Engine.BulkSpam(ctx, targets, spam, destFolder)
	e.record(destFolder, results)
	return results
}

// record tells the hub the new UIDs results name, by their folder's
// UIDVALIDITY.
func (e *recordingEngine) record(destFolder string, results []imap.BulkResult) {
	byValidity := make(map[uint32][]uint32)
	for _, r := range results {
		if r.Err == nil && r.NewUIDKnown {
			byValidity[r.NewUIDValidity] = append(byValidity[r.NewUIDValidity], r.NewUID)
		}
	}
	for validity, uids := range byValidity {
		e.hub.MovedIn(e.accountID, destFolder, validity, uids)
	}
}
