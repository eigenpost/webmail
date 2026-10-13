package pool

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/imapio/imapio/backend/internal/imap"
)

// errLeaseClosed is returned by every method of a Lease after Close.
var errLeaseClosed = errors.New("imap pool: lease already closed")

// errPooledConnect is returned by Lease.Connect: a pooled session is
// already logged in, and its credentials are part of its pool key.
var errPooledConnect = errors.New("imap pool: a leased session is already connected")

// Lease is one request's exclusive use of one pooled session. It
// implements imap.Engine by forwarding to the session; Close gives the
// session back to the pool instead of logging out.
type Lease struct {
	p    *Pool
	slot *accountSlot
	s    *imap.Session

	mu     sync.Mutex
	closed bool
}

var _ imap.Engine = (*Lease)(nil)

func newLease(p *Pool, slot *accountSlot, s *imap.Session) *Lease {
	return &Lease{p: p, slot: slot, s: s}
}

// session returns the leased session, or errLeaseClosed after Close.
func (l *Lease) session() (*imap.Session, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, errLeaseClosed
	}
	return l.s, nil
}

// check closes every session of the account when the server demanded
// re-authentication (FR-008).
func (l *Lease) check(err error) {
	var reauth *imap.ErrReauthRequired
	if err != nil && errors.As(err, &reauth) {
		if cerr := l.p.CloseAccount(context.Background(), l.slot.accountID); cerr != nil {
			l.p.cfg.Logger.Warn("imap pool: closing sessions after reauth failed", "accountID", l.slot.accountID, "error", cerr)
		}
	}
}

// Close returns the session to the pool (or closes it, when it is no
// longer usable or its account is being closed). Safe to call more than
// once; later calls do nothing.
func (l *Lease) Close(ctx context.Context) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	l.p.release(l.slot, l.s)
	return nil
}

// Connect is not allowed on a leased session; see errPooledConnect.
func (l *Lease) Connect(ctx context.Context, cfg imap.SessionConfig) error {
	return errPooledConnect
}

func (l *Lease) ListFolders(ctx context.Context) ([]imap.Folder, error) {
	s, err := l.session()
	if err != nil {
		return nil, err
	}
	v, err := s.ListFolders(ctx)
	l.check(err)
	return v, err
}

func (l *Lease) ListMessages(ctx context.Context, folder string, window imap.FetchWindow) ([]imap.MessageSummary, uint32, error) {
	s, err := l.session()
	if err != nil {
		return nil, 0, err
	}
	v, uidValidity, err := s.ListMessages(ctx, folder, window)
	l.check(err)
	return v, uidValidity, err
}

func (l *Lease) FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error) {
	s, err := l.session()
	if err != nil {
		return nil, 0, err
	}
	v, uidValidity, err := s.FetchMessagesByUID(ctx, folder, uids, deferPreviews)
	l.check(err)
	return v, uidValidity, err
}

func (l *Lease) FetchBodyPart(ctx context.Context, folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
	s, err := l.session()
	if err != nil {
		return nil, imap.BodyPartMeta{}, err
	}
	rc, meta, err := s.FetchBodyPart(ctx, folder, uid, partPath)
	l.check(err)
	return rc, meta, err
}

func (l *Lease) Capabilities(ctx context.Context) (map[string]bool, error) {
	s, err := l.session()
	if err != nil {
		return nil, err
	}
	return s.Capabilities(ctx)
}

func (l *Lease) SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.SetFlags(ctx, folder, uid, uidValidity, add, remove)
	l.check(err)
	return err
}

func (l *Lease) ResolveSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	s, err := l.session()
	if err != nil {
		return "", err
	}
	v, err := s.ResolveSpecialFolder(ctx, kind)
	l.check(err)
	return v, err
}

func (l *Lease) Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	s, err := l.session()
	if err != nil {
		return imap.DestUID{}, err
	}
	dest, err := s.Move(ctx, folder, uid, uidValidity, destFolder)
	l.check(err)
	return dest, err
}

func (l *Lease) Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
	s, err := l.session()
	if err != nil {
		return nil, err
	}
	v, err := s.Search(ctx, folder, q)
	l.check(err)
	return v, err
}

func (l *Lease) CreateFolder(ctx context.Context, parent, name string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.CreateFolder(ctx, parent, name)
	l.check(err)
	return err
}

func (l *Lease) RenameFolder(ctx context.Context, folder, newName string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.RenameFolder(ctx, folder, newName)
	l.check(err)
	return err
}

func (l *Lease) DeleteFolder(ctx context.Context, folder string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.DeleteFolder(ctx, folder)
	l.check(err)
	return err
}

func (l *Lease) SubscribeFolder(ctx context.Context, folder string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.SubscribeFolder(ctx, folder)
	l.check(err)
	return err
}

func (l *Lease) UnsubscribeFolder(ctx context.Context, folder string) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.UnsubscribeFolder(ctx, folder)
	l.check(err)
	return err
}

func (l *Lease) Copy(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	s, err := l.session()
	if err != nil {
		return imap.DestUID{}, err
	}
	dest, err := s.Copy(ctx, folder, uid, uidValidity, destFolder)
	l.check(err)
	return dest, err
}

func (l *Lease) PermanentDelete(ctx context.Context, uid, uidValidity uint32) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.PermanentDelete(ctx, uid, uidValidity)
	l.check(err)
	return err
}

func (l *Lease) EmptyTrash(ctx context.Context) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.EmptyTrash(ctx)
	l.check(err)
	return err
}

func (l *Lease) BulkSetFlags(ctx context.Context, targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
	s, err := l.session()
	if err != nil {
		return bulkError(targets, err)
	}
	return s.BulkSetFlags(ctx, targets, add, remove)
}

func (l *Lease) BulkMove(ctx context.Context, targets []imap.BulkTarget, destFolder string) []imap.BulkResult {
	s, err := l.session()
	if err != nil {
		return bulkError(targets, err)
	}
	return s.BulkMove(ctx, targets, destFolder)
}

func (l *Lease) BulkDelete(ctx context.Context, targets []imap.BulkTarget) []imap.BulkResult {
	s, err := l.session()
	if err != nil {
		return bulkError(targets, err)
	}
	return s.BulkDelete(ctx, targets)
}

func (l *Lease) EnsureSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	s, err := l.session()
	if err != nil {
		return "", err
	}
	v, err := s.EnsureSpecialFolder(ctx, kind)
	l.check(err)
	return v, err
}

func (l *Lease) SaveDraft(ctx context.Context, raw []byte, messageID string) (string, uint32, error) {
	s, err := l.session()
	if err != nil {
		return "", 0, err
	}
	folder, uid, err := s.SaveDraft(ctx, raw, messageID)
	l.check(err)
	return folder, uid, err
}

func (l *Lease) ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (string, uint32, bool, error) {
	s, err := l.session()
	if err != nil {
		return "", 0, false, err
	}
	folder, newUID, removed, err := s.ReplaceDraft(ctx, oldUID, raw, messageID)
	l.check(err)
	return folder, newUID, removed, err
}

func (l *Lease) DeleteDraft(ctx context.Context, uid uint32) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.DeleteDraft(ctx, uid)
	l.check(err)
	return err
}

func (l *Lease) SaveSentCopy(ctx context.Context, raw []byte) error {
	s, err := l.session()
	if err != nil {
		return err
	}
	err = s.SaveSentCopy(ctx, raw)
	l.check(err)
	return err
}

func (l *Lease) ServerFilesSentMail(ctx context.Context) (bool, error) {
	s, err := l.session()
	if err != nil {
		return false, err
	}
	return s.ServerFilesSentMail(ctx)
}

// bulkError answers every target of a bulk call with err.
func bulkError(targets []imap.BulkTarget, err error) []imap.BulkResult {
	out := make([]imap.BulkResult, len(targets))
	for i, t := range targets {
		out[i] = imap.BulkResult{Folder: t.Folder, UID: t.UID, Err: err}
	}
	return out
}

func (l *Lease) FetchPreviews(ctx context.Context, folder string, uids []uint32) (map[uint32]string, error) {
	s, err := l.session()
	if err != nil {
		return nil, err
	}
	v, err := s.FetchPreviews(ctx, folder, uids)
	l.check(err)
	return v, err
}

// FolderStatus is Session.FolderStatus: a folder's message and unseen
// counts (the live-update inbox poller, specs/010 research.md §10).
func (l *Lease) FolderStatus(ctx context.Context, folder string) (messages, unseen uint32, err error) {
	s, err := l.session()
	if err != nil {
		return 0, 0, err
	}
	messages, unseen, err = s.FolderStatus(ctx, folder)
	l.check(err)
	return messages, unseen, err
}
