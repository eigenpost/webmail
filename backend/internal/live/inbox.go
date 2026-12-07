package live

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// inboxPoller keeps one account's inbox counts current for its watches,
// so the inbox's unread count stays right while another folder is open:
// a STATUS INBOX on a normal pooled session every inboxEvery
// while a folder other than the inbox is watched, and right away when the
// inbox watch saw a change. It sends "inbox" only when the counts change.
// It polls with the current settings of one of its watches, so a restarted
// watch's fresh credentials are used, and a credential rejection ends the
// account's watches.
type inboxPoller struct {
	h         *Hub
	accountID string

	now    chan struct{}
	cancel context.CancelFunc
	done   chan struct{} // closed when run returns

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
		p = &inboxPoller{h: h, accountID: w.accountID, now: make(chan struct{}, 1), cancel: cancel, done: make(chan struct{}), watches: make(map[*watch]bool)}
		h.inboxes[w.accountID] = p
		h.wg.Add(1)
		go p.run(ctx)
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

func (p *inboxPoller) run(ctx context.Context) {
	defer p.h.wg.Done()
	defer close(p.done)
	ticker := time.NewTicker(p.h.inboxEvery)
	defer ticker.Stop()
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
		userID, cfg, ok := p.config()
		if !ok {
			continue
		}
		p.poll(ctx, userID, cfg)
	}
}

// config returns the current settings of one of the poller's watches.
func (p *inboxPoller) config() (string, imap.SessionConfig, bool) {
	p.h.mu.Lock()
	var source *watch
	for w := range p.watches {
		source = w
		break
	}
	p.h.mu.Unlock()
	if source == nil {
		return "", imap.SessionConfig{}, false
	}
	userID, cfg := source.config()
	return userID, cfg, true
}

// poll reads the inbox counts on a pooled session and, when they changed
// since the last poll, sends "inbox" to every watch of the account. The
// first poll only records them: the folder list already shows them.
func (p *inboxPoller) poll(ctx context.Context, userID string, cfg imap.SessionConfig) {
	lease, err := p.h.pool.Lease(ctx, userID, cfg)
	if err != nil {
		var reauth *imap.ErrReauthRequired
		if errors.As(err, &reauth) {
			// The credentials stopped working: end the account's watches
			// (and so this poller) instead of retrying them; the streams
			// reconnect and resolve the account afresh.
			p.h.logger.Info("live: inbox poll: credentials rejected; ending the account's watches", "accountID", p.accountID)
			p.h.mu.Lock()
			p.h.endAccountLocked(p.accountID)
			p.h.mu.Unlock()
			return
		}
		p.h.logger.Debug("live: inbox poll: no session", "accountID", p.accountID, "error", err)
		return
	}
	messages, unseen, err := lease.FolderStatus(ctx, "INBOX")
	if cerr := lease.Close(ctx); cerr != nil {
		p.h.logger.Debug("live: inbox poll: release session", "accountID", p.accountID, "error", cerr)
	}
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
