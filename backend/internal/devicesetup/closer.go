package devicesetup

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

const (
	// closeEvery is how often links past their time are closed: a link's app
	// password outlives it by at most this much.
	closeEvery = time.Minute
	// giveUpAfter is how long past its close a link whose app password can't be
	// checked is kept for another try. After that the row goes, and the app
	// password stays in the person's list to remove by hand.
	giveUpAfter = 24 * time.Hour
	// closeTimeout bounds closing one link: a listing and a removal at the
	// identity service.
	closeTimeout = 45 * time.Second
)

// Links are the stored links as the closer sees them. *Store is one.
type Links interface {
	Due(ctx context.Context, before time.Time) ([]Due, error)
	Delete(ctx context.Context, tokenHash []byte) error
}

// AppPasswords lists and removes an account's app passwords. *identity.Tokens
// is one.
type AppPasswords interface {
	ListAppPasswords(ctx context.Context, userID, accountID string) ([]identity.AppPassword, error)
	RemoveAppPassword(ctx context.Context, userID, accountID string, id int64) error
}

// Closer closes links past their time, removing each one's app password when
// it was never used.
type Closer struct {
	Links Links
	// AppPasswords is nil when the identity service isn't set up: no app
	// password can be checked, and a link's row simply goes.
	AppPasswords AppPasswords
	Logger       *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Run closes links every minute until ctx ends.
func (c Closer) Run(ctx context.Context) {
	ticker := time.NewTicker(closeEvery)
	defer ticker.Stop()
	for {
		c.Close(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Close closes every link past its time once. A link whose app password
// couldn't be checked or removed for a passing reason stays for the next round.
func (c Closer) Close(ctx context.Context) {
	now := c.now()
	due, err := c.Links.Due(ctx, now.Add(-LinkOpen))
	if err != nil {
		if ctx.Err() == nil {
			c.logger().ErrorContext(ctx, "device setup: listing links to close failed", "error", err)
		}
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if !c.settle(ctx, d, now) {
			continue
		}
		if err := c.Links.Delete(ctx, d.TokenHash); err != nil {
			c.logger().ErrorContext(ctx, "device setup: deleting a closed link failed", "accountID", d.AccountID, "error", err)
		}
	}
}

// settle removes d's app password when it was never used, and reports
// whether d's row can go.
func (c Closer) settle(ctx context.Context, d Due, now time.Time) bool {
	log := c.logger().With("accountID", d.AccountID, "appPasswordID", d.AppPasswordID)
	if c.AppPasswords == nil {
		log.WarnContext(ctx, "device setup: a link closed while the identity service is off; its app password stays if it exists")
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, closeTimeout)
	defer cancel()
	err := c.removeUnused(ctx, d)
	switch {
	case err == nil:
		return true
	case errors.Is(err, identity.ErrNotFound):
		// Removed meanwhile, in Settings or by an earlier round.
		return true
	case accountGone(err):
		log.InfoContext(ctx, "device setup: a link closed, but its account can't be reached until it signs in again; its app password stays", "error", err)
		return true
	case now.Sub(d.CreatedAt.Add(LinkOpen)) > giveUpAfter:
		log.ErrorContext(ctx, "device setup: giving up on removing an unused app password; it stays", "error", err)
		return true
	default:
		log.WarnContext(ctx, "device setup: removing an unused app password failed; trying again next round", "error", err)
		return false
	}
}

// removeUnused removes d's app password when it was never used.
func (c Closer) removeUnused(ctx context.Context, d Due) error {
	list, err := c.AppPasswords.ListAppPasswords(ctx, d.UserID, d.AccountID)
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.ID != d.AppPasswordID {
			continue
		}
		if !p.LastUsed.IsZero() {
			return nil
		}
		return c.AppPasswords.RemoveAppPassword(ctx, d.UserID, d.AccountID, d.AppPasswordID)
	}
	return identity.ErrNotFound
}

// accountGone reports an error that no later round would get past: the account
// is gone, or the person must sign in to it again.
func accountGone(err error) bool {
	return errors.Is(err, auth.ErrMailAccountNotFound) ||
		errors.Is(err, identity.ErrInvalidGrant) ||
		errors.Is(err, identity.ErrSetupRequired) ||
		errors.Is(err, identity.ErrFactorNeeded)
}

func (c Closer) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c Closer) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}
