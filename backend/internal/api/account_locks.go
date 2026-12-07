package api

import "sync"

// AccountLocks serializes draft mutations (replace, discard, and the
// draft removal after a send) per mail account, across requests. Every request gets its own
// IMAP session (cmd/server/main.go's resolveIMAPEngine), so Session's own
// mutex can't order two browser tabs autosaving the same draft; this lock
// can, which is what makes "the second replace of a stale UID gets 409
// draft_gone instead of a duplicate" hold.
//
// Limitation (documented, accepted): the lock lives in this process only. It
// does not order Eigenpost against another mail client editing the same draft,
// nor several Eigenpost replicas; ordering those would need CONDSTORE
// (conditional STORE on the draft's mod-sequence) if Eigenpost is ever scaled out.
//
// The zero value is ready to use. Locks are created lazily and never
// removed; one small mutex per account that has edited a draft is
// negligible.
type AccountLocks struct {
	locks sync.Map // accountID -> *sync.Mutex
}

// NewAccountLocks returns an empty AccountLocks, for sharing one instance
// between the draft and send handlers (cmd/server/main.go).
func NewAccountLocks() *AccountLocks {
	return &AccountLocks{}
}

// Lock blocks until accountID's lock is held and returns the function that
// releases it.
func (l *AccountLocks) Lock(accountID string) (unlock func()) {
	m, _ := l.locks.LoadOrStore(accountID, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
