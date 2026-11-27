package main

import (
	"context"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/live"
	"github.com/imapio/webmail/backend/internal/secrets"
)

// liveWatchResolver reads an account's current IMAP settings from the
// store for a restarting live watch, which has no request to read them
// from.
func liveWatchResolver(lookup func(ctx context.Context, userID, accountID string) (auth.MailAccount, error), keyring *secrets.Keyring, dialFor auth.DialPolicy) live.Resolver {
	return func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error) {
		account, err := lookup(ctx, userID, accountID)
		if err != nil {
			return imap.SessionConfig{}, err
		}
		return imapSessionConfig(keyring, dialFor, account)
	}
}

// notifySource reads what a user's notification stream watches: whether
// notifications are on, every account whose credentials work with its
// notified folders, and the person's own addresses. resume, when set, says
// where a user's notifier should resume (push keeps that for the people it
// watches); nil starts every notifier fresh.
func notifySource(service auth.Service, store auth.Store, keyring *secrets.Keyring, dialFor auth.DialPolicy, resume func(userID string) map[string]map[string]live.FolderPosition) live.NotifySource {
	return func(ctx context.Context, userID string) (live.NotifyChoices, error) {
		prefs, _, err := store.GetPreferences(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		if !prefs.Flag("notifications") {
			return live.NotifyChoices{}, nil
		}
		user, err := service.GetUser(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		summaries, err := service.ListAccounts(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		choices := live.NotifyChoices{On: true, Own: api.OwnAddresses(user, summaries)}
		if resume != nil {
			choices.Resume = resume(userID)
		}
		for _, summary := range summaries {
			// An account whose credentials stopped working would only log
			// in and fail every round; it notifies again once updated.
			if summary.CredentialStatus != auth.CredentialStatusOK {
				continue
			}
			account, err := store.GetMailAccount(ctx, userID, summary.ID)
			if err != nil {
				return live.NotifyChoices{}, err
			}
			cfg, err := imapSessionConfig(keyring, dialFor, account)
			if err != nil {
				return live.NotifyChoices{}, err
			}
			choices.Accounts = append(choices.Accounts, live.NotifyAccount{Config: cfg, Folders: prefs.NotifyFolders(summary.ID)})
		}
		return choices, nil
	}
}
