package pool

import "context"

// CloseAccount closes every session of accountID before returning: idle
// ones now, leased and watching ones as soon as they are returned (they are
// never lent again). The next lease for the account connects afresh. Used
// when its credentials change, it is removed, or its server demands
// re-authentication (FR-008).
func (p *Pool) CloseAccount(ctx context.Context, accountID string) error {
	p.mu.Lock()
	idle := p.closeSlotsLocked(func(sl *accountSlot) bool { return sl.accountID == accountID })
	p.mu.Unlock()
	p.closeAll(idle, "closing")
	return nil
}

// CloseUser closes every session of every account userID owns, as
// CloseAccount does, for logout.
func (p *Pool) CloseUser(ctx context.Context, userID string) error {
	p.mu.Lock()
	idle := p.closeSlotsLocked(func(sl *accountSlot) bool { return sl.userID == userID })
	p.mu.Unlock()
	p.closeAll(idle, "closing")
	return nil
}
