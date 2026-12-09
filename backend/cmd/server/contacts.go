package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// accountReader is the part of the store contacts need: the person and their primary mailbox.
type accountReader interface {
	GetUserByID(ctx context.Context, id string) (auth.User, error)
	GetMailAccount(ctx context.Context, ownerUserID string, accountID string) (auth.MailAccount, error)
}

// contactsSource opens a person's address book: their primary mailbox's server's, when the operator
// named one for its domain, else the one Eigenpost keeps.
func contactsSource(cfg *config.Config, accounts accountReader, keyring *secrets.Keyring, pool *pgxpool.Pool) api.ContactsSource {
	return func(ctx context.Context, caller auth.User) (contacts.Book, string, error) {
		// A request carries only the person's id; their addresses are in the store.
		user, err := accounts.GetUserByID(ctx, caller.ID)
		if err != nil {
			return nil, api.ContactsInEigenpost, fmt.Errorf("contacts: user: %w", err)
		}
		domain := domainOf(user.SignInSubject())
		server, ok := cfg.ServerFor(domain)
		if !ok || server.Contacts == nil || user.PrimaryAccountID == "" {
			return eigenpostBook(ctx, pool, user), api.ContactsInEigenpost, nil
		}
		account, err := accounts.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
		if err != nil {
			return nil, api.ContactsOnServer, fmt.Errorf("contacts: primary account: %w", err)
		}
		// An account signed in through Google or Microsoft, or with tokens from
		// the bundled server, has no password for the server's address book,
		// so Eigenpost keeps it.
		if account.IsProvider() || account.SignsInWithTokens() {
			return eigenpostBook(ctx, pool, user), api.ContactsInEigenpost, nil
		}
		secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return nil, api.ContactsOnServer, fmt.Errorf("contacts: credentials: %w", err)
		}
		book, err := contacts.NewCardDAVBook(ctx, server.Contacts.URL, account.IMAPUsername, string(secret))
		if err != nil {
			return nil, api.ContactsOnServer, err
		}
		return book, api.ContactsOnServer, nil
	}
}

// eigenpostBook is the address book Eigenpost keeps for user, with any contacts an
// import copied for their address moved in first. Contacts that can't be
// moved now stay waiting for the next time, so the book still opens. Without
// a database (some tests) there is nothing to move.
func eigenpostBook(ctx context.Context, pool *pgxpool.Pool, user auth.User) contacts.Book {
	if pool == nil {
		return contacts.NewPostgresBook(pool, user.ID)
	}
	if _, err := contacts.ClaimImported(ctx, pool, user.ID, user.SignInSubject()); err != nil {
		slog.Default().ErrorContext(ctx, "contacts: moving in imported contacts failed", "userID", user.ID, "error", err)
	}
	return contacts.NewPostgresBook(pool, user.ID)
}

func domainOf(address string) string {
	_, domain, _ := strings.Cut(address, "@")
	return strings.ToLower(domain)
}

// authservFor names the server whose sender verdicts count for an account: the servers entry's
// authservId, else the account's IMAP host. "" when the account can't be read, so nothing counts.
func authservFor(cfg *config.Config, accounts accountReader) func(*http.Request, string) string {
	return func(r *http.Request, accountID string) string {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			return ""
		}
		account, err := accounts.GetMailAccount(r.Context(), caller.ID, accountID)
		if err != nil {
			return ""
		}
		domain := domainOf(account.IMAPUsername)
		if domain == "" {
			user, err := accounts.GetUserByID(r.Context(), caller.ID)
			if err != nil {
				return ""
			}
			domain = domainOf(user.SignInSubject())
		}
		if server, ok := cfg.ServerFor(domain); ok && server.AuthservID != "" {
			return server.AuthservID
		}
		return strings.ToLower(account.IMAPHost)
	}
}
