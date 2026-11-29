package auth

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sort"
	"time"
)

var _ AssistantStore = (*fakeStore)(nil)

// fakeAssistantData is fakeStore's assistant tables, guarded by fakeStore.mu.
// Its zero value is empty and ready.
type fakeAssistantData struct {
	connections []fakeAssistant // oldest first
	activity    []AssistantActivity
	nextEntry   int64
	drafts      []AssistantDraft
}

type fakeAssistant struct {
	conn AssistantConnection
	hash []byte
}

// dropAccount is the cascade of deleting an account: its grants and draft rows go.
func (d *fakeAssistantData) dropAccount(accountID string) {
	for i := range d.connections {
		c := &d.connections[i].conn
		c.AccountIDs = slices.DeleteFunc(slices.Clone(c.AccountIDs), func(id string) bool { return id == accountID })
	}
	d.drafts = slices.DeleteFunc(d.drafts, func(r AssistantDraft) bool { return r.AccountID == accountID })
}

func (d *fakeAssistantData) find(userID, id string) int {
	return slices.IndexFunc(d.connections, func(a fakeAssistant) bool { return a.conn.ID == id && a.conn.UserID == userID })
}

func cloneAssistant(c AssistantConnection) AssistantConnection {
	c.AccountIDs = slices.Clone(c.AccountIDs)
	return c
}

// ownsAll reports whether every account is userID's. f.mu must be held.
func (f *fakeStore) ownsAll(userID string, accountIDs []string) bool {
	for _, id := range accountIDs {
		if a, ok := f.mailAccounts[id]; !ok || a.OwnerUserID != userID {
			return false
		}
	}
	return true
}

func (f *fakeStore) CreateAssistantConnection(ctx context.Context, c AssistantConnection, secretHash []byte) (AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return AssistantConnection{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[c.UserID]; !ok {
		return AssistantConnection{}, ErrUserNotFound
	}
	if !f.ownsAll(c.UserID, c.AccountIDs) {
		return AssistantConnection{}, ErrInvalidAssistantAccounts
	}
	for _, a := range f.assistants.connections {
		if bytes.Equal(a.hash, secretHash) {
			return AssistantConnection{}, errors.New("auth: fakeStore: secret hash already stored")
		}
	}
	c.ID = fakeID()
	c.CreatedAt = time.Now()
	c.LastUsedAt, c.RevokedAt = nil, nil
	c.AccountIDs = slices.Sorted(slices.Values(c.AccountIDs))
	f.assistants.connections = append(f.assistants.connections, fakeAssistant{conn: cloneAssistant(c), hash: bytes.Clone(secretHash)})
	return c, nil
}

func (f *fakeStore) ListAssistantConnections(ctx context.Context, userID string) ([]AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []AssistantConnection
	for _, a := range f.assistants.connections {
		if a.conn.UserID == userID {
			out = append(out, cloneAssistant(a.conn))
		}
	}
	return out, nil
}

func (f *fakeStore) GetAssistantConnection(ctx context.Context, userID, id string) (AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return AssistantConnection{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.assistants.find(userID, id)
	if i < 0 {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	return cloneAssistant(f.assistants.connections[i].conn), nil
}

func (f *fakeStore) FindAssistantBySecretHash(ctx context.Context, secretHash []byte) (AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return AssistantConnection{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.assistants.connections {
		if bytes.Equal(a.hash, secretHash) {
			if a.conn.Revoked() {
				return AssistantConnection{}, ErrAssistantRevoked
			}
			return cloneAssistant(a.conn), nil
		}
	}
	return AssistantConnection{}, ErrAssistantNotFound
}

func (f *fakeStore) UpdateAssistantConnection(ctx context.Context, userID, id string, change AssistantChange) (AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return AssistantConnection{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.assistants.find(userID, id)
	if i < 0 {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	next, err := applyAssistantChange(cloneAssistant(f.assistants.connections[i].conn), change)
	if err != nil {
		return AssistantConnection{}, err
	}
	if !f.ownsAll(userID, next.AccountIDs) {
		return AssistantConnection{}, ErrInvalidAssistantAccounts
	}
	f.assistants.connections[i].conn = cloneAssistant(next)
	return next, nil
}

func (f *fakeStore) RevokeAssistantConnection(ctx context.Context, userID, id string, at time.Time) (AssistantConnection, error) {
	if err := ctx.Err(); err != nil {
		return AssistantConnection{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.assistants.find(userID, id)
	if i < 0 {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	c := &f.assistants.connections[i].conn
	if c.RevokedAt == nil {
		c.RevokedAt = &at
	}
	return cloneAssistant(*c), nil
}

func (f *fakeStore) RevokeAllAssistantConnections(ctx context.Context, userID string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.assistants.connections {
		c := &f.assistants.connections[i].conn
		if c.UserID == userID && c.RevokedAt == nil {
			c.RevokedAt = &at
		}
	}
	return nil
}

func (f *fakeStore) DeleteAssistantConnection(ctx context.Context, userID, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.assistants.find(userID, id)
	if i < 0 {
		return ErrAssistantNotFound
	}
	f.assistants.connections = slices.Delete(f.assistants.connections, i, i+1)
	f.assistants.activity = slices.DeleteFunc(f.assistants.activity, func(e AssistantActivity) bool { return e.ConnectionID == id })
	f.assistants.drafts = slices.DeleteFunc(f.assistants.drafts, func(d AssistantDraft) bool { return d.ConnectionID == id })
	return nil
}

func (f *fakeStore) TouchAssistantConnection(ctx context.Context, userID, id string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.assistants.find(userID, id)
	if i < 0 {
		return ErrAssistantNotFound
	}
	c := &f.assistants.connections[i].conn
	if c.LastUsedAt == nil || !c.LastUsedAt.After(at.Add(-assistantTouchInterval)) {
		c.LastUsedAt = &at
	}
	return nil
}

func (f *fakeStore) AppendAssistantActivity(ctx context.Context, e AssistantActivity) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.ContainsFunc(f.assistants.connections, func(a fakeAssistant) bool { return a.conn.ID == e.ConnectionID }) {
		return ErrAssistantNotFound
	}
	f.assistants.nextEntry++
	e.ID = f.assistants.nextEntry
	f.assistants.activity = append(f.assistants.activity, e)
	return nil
}

func (f *fakeStore) ListAssistantActivity(ctx context.Context, userID, id string, before int64, limit int) ([]AssistantActivity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.assistants.find(userID, id) < 0 {
		return nil, nil
	}
	var out []AssistantActivity
	for i := len(f.assistants.activity) - 1; i >= 0 && len(out) < limit; i-- {
		e := f.assistants.activity[i]
		if e.ConnectionID == id && (before == 0 || e.ID < before) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) PruneAssistantActivity(ctx context.Context, cutoff time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	before := len(f.assistants.activity)
	f.assistants.activity = slices.DeleteFunc(f.assistants.activity, func(e AssistantActivity) bool { return e.At.Before(cutoff) })
	return int64(before - len(f.assistants.activity)), nil
}

func sameDraft(d AssistantDraft, accountID, folder string, uidValidity, uid uint32) bool {
	return d.AccountID == accountID && d.Folder == folder && d.UIDValidity == uidValidity && d.UID == uid
}

// draftOf returns the index of userID's draft row, or -1. f.mu must be held.
func (f *fakeStore) draftOf(userID, accountID, folder string, uidValidity, uid uint32) int {
	return slices.IndexFunc(f.assistants.drafts, func(d AssistantDraft) bool {
		return sameDraft(d, accountID, folder, uidValidity, uid) && f.assistants.find(userID, d.ConnectionID) >= 0
	})
}

func (f *fakeStore) InsertAssistantDraft(ctx context.Context, userID string, d AssistantDraft) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.assistants.find(userID, d.ConnectionID) < 0 || !f.ownsAll(userID, []string{d.AccountID}) {
		return ErrAssistantNotFound
	}
	now := time.Now()
	d.ConnectionName, d.UpdatedAt = "", now
	if i := slices.IndexFunc(f.assistants.drafts, func(r AssistantDraft) bool {
		return sameDraft(r, d.AccountID, d.Folder, d.UIDValidity, d.UID)
	}); i >= 0 {
		d.CreatedAt = f.assistants.drafts[i].CreatedAt
		f.assistants.drafts[i] = d
		return nil
	}
	d.CreatedAt = now
	f.assistants.drafts = append(f.assistants.drafts, d)
	return nil
}

// withName fills in the connection's name, as the store's join does. f.mu must be held.
func (f *fakeStore) withName(d AssistantDraft) AssistantDraft {
	for _, a := range f.assistants.connections {
		if a.conn.ID == d.ConnectionID {
			d.ConnectionName = a.conn.Name
		}
	}
	return d
}

func (f *fakeStore) FindAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) (AssistantDraft, error) {
	if err := ctx.Err(); err != nil {
		return AssistantDraft{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.draftOf(userID, accountID, folder, uidValidity, uid)
	if i < 0 {
		return AssistantDraft{}, ErrAssistantDraftNotFound
	}
	return f.withName(f.assistants.drafts[i]), nil
}

func (f *fakeStore) MoveAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, oldUID, newUID uint32, messageID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.draftOf(userID, accountID, folder, uidValidity, oldUID)
	if i < 0 {
		return ErrAssistantDraftNotFound
	}
	d := &f.assistants.drafts[i]
	d.UID, d.MessageID, d.UpdatedAt = newUID, messageID, time.Now()
	return nil
}

func (f *fakeStore) DeleteAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.draftOf(userID, accountID, folder, uidValidity, uid); i >= 0 {
		f.assistants.drafts = slices.Delete(f.assistants.drafts, i, i+1)
	}
	return nil
}

func (f *fakeStore) ListAssistantDrafts(ctx context.Context, userID, accountID string) ([]AssistantDraft, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []AssistantDraft
	for _, d := range f.assistants.drafts {
		if d.AccountID == accountID && f.assistants.find(userID, d.ConnectionID) >= 0 {
			out = append(out, f.withName(d))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		if a.UIDValidity != b.UIDValidity {
			return a.UIDValidity < b.UIDValidity
		}
		return a.UID < b.UID
	})
	return out, nil
}
