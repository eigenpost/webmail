package main

import (
	"context"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/live"
)

// mailboxes finds people's own mailboxes on the bundled server, for their
// junk settings and Rejects folder; nil without one.
func (b *bundledServer) mailboxes() *api.BundledMailboxes {
	if b == nil {
		return nil
	}
	return api.NewBundledMailboxes(b.mox, b.config.IMAP.Host)
}

// quietRejects keeps each bundled account's Rejects folder out of
// notifications and unseen counts, as Spam is; none without the bundled
// server.
func quietRejects(mailboxes *api.BundledMailboxes, account func(ctx context.Context, userID, accountID string) (auth.MailAccount, error)) []live.HubOption {
	if mailboxes == nil {
		return nil
	}
	return []live.HubOption{live.WithQuietFolders(func(ctx context.Context, userID, accountID string) ([]string, error) {
		a, err := account(ctx, userID, accountID)
		if err != nil {
			return nil, err
		}
		name, err := mailboxes.Rejects(ctx, a)
		if err != nil || name == "" {
			return nil, err
		}
		return []string{name}, nil
	})}
}
