package live

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// inboxPoller keeps one account's inbox counts current for its watches
// (FR-013): a STATUS INBOX on a normal pooled session every inboxEvery
// while a folder other than the inbox is watched, and right away when the
// inbox watch saw a change. It sends "inbox" only when the counts change.
type inboxPoller struct {
	h         *Hub
	accountID string

	now    chan struct{}
	cancel context.CancelFunc

	// Guarded by h.mu.
	watches map[*watch]bool

	mu       sync.Mutex
	known    bool
	messages uint32
	unseen   uint32
}

// joinInbox adds w to its account's poller, starting the poller if needed.
func (h *Hub) joinInbox(w *watch) *inboxPoller {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.inboxes[w.accountID]
	if !ok {
		ctx, cancel := context.WithCancel(h.ctx)
		p = &inboxPoller{h: h, accountID: w.accountID, now: make(chan struct{}, 1), cancel: cancel, watches: make(map[*watch]bool)}
		h.inboxes[w.accountID] = p
		h.wg.Add(1)
		go p.run(ctx, w)
	}
	p.watches[w] = true
	return p
}

// leaveInbox removes w; the last watch stops the poller.
func (h *Hub) leaveInbox(w *watch, p *inboxPoller) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(p.watches, w)
	if len(p.watches) == 0 && h.inboxes[w.accountID] == p {
		delete(h.inboxes, w.accountID)
		p.cancel()
	}
}

// pollNow asks for a poll without waiting for the next tick.
func (p *inboxPoller) pollNow() {
	select {
	case p.now <- struct{}{}:
	default:
	}
}

// wantsTicks reports whether any of the account's watches is on a folder
// other than the inbox.
func (p *inboxPoller) wantsTicks() bool {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	for w := range p.watches {
		if !strings.EqualFold(w.folder, "INBOX") {
			return true
		}
	}
	return false
}

func (p *inboxPoller) run(ctx context.Context, first *watch) {
	defer p.h.wg.Done()
	ticker := time.NewTicker(p.h.inboxEvery)
	defer ticker.Stop()
	userID, cfg := first.userID, first.cfg
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !p.wantsTicks() {
				continue
			}
		case <-p.now:
		}
		p.poll(ctx, userID, cfg)
	}
}

// poll reads the inbox counts on a pooled session and, when they changed
// since the last poll, sends "inbox" to every watch of the account. The
// first poll only records them: the folder list already shows them.
func (p *inboxPoller) poll(ctx context.Context, userID string, cfg imap.SessionConfig) {
	lease, err := p.h.pool.Lease(ctx, userID, cfg)
	if err != nil {
		p.h.logger.Debug("live: inbox poll: no session", "accountID", p.accountID, "error", err)
		return
	}
	messages, unseen, err := lease.FolderStatus(ctx, "INBOX")
	_ = lease.Close(ctx)
	if err != nil {
		p.h.logger.Debug("live: inbox poll failed", "accountID", p.accountID, "error", err)
		return
	}

	p.mu.Lock()
	changed := p.known && (messages != p.messages || unseen != p.unseen)
	p.known, p.messages, p.unseen = true, messages, unseen
	p.mu.Unlock()
	if !changed {
		return
	}

	p.h.mu.Lock()
	watches := make([]*watch, 0, len(p.watches))
	for w := range p.watches {
		watches = append(watches, w)
	}
	p.h.mu.Unlock()
	for _, w := range watches {
		w.emit(EventInbox, InboxData{Messages: messages, Unseen: unseen})
	}
}
