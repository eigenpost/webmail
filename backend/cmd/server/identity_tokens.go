package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// identityClientSecretEnv names Eigenpost's client secret at the bundled
// server's identity service.
const identityClientSecretEnv = "EIGENPOST_IDENTITY_CLIENT_SECRET"

// identityStore is where the identity service's tokens are kept: in the
// account rows, sealed like the passwords. Its store is set once the
// database is up, before the server starts; nothing asks for a token before.
type identityStore struct {
	store   identityRows
	keyring *secrets.Keyring
}

// identityRows is what identityStore needs of the auth store.
type identityRows interface {
	GetMailAccount(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error)
	SwitchMailAccountToIdentity(ctx context.Context, ownerUserID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error
	RotateIdentityRefresh(ctx context.Context, ownerUserID, accountID, sessionID string, refresh []byte) error
}

// identityTokens is the bundled server's identity service with the access
// tokens kept for the accounts on it, and the store it keeps them in; nil
// for both when the operator file names no identity service or the secret
// isn't set, and mailboxes on the bundled server keep their password.
func (b *bundledServer) identityTokens(logger *slog.Logger, keyring *secrets.Keyring) (*identity.Tokens, *identityStore, error) {
	if b == nil || b.config.Identity == nil {
		if os.Getenv(identityClientSecretEnv) != "" {
			logger.Warn("the identity client secret is set, but the operator file's bundled block names no identity service; mailboxes keep their passwords", "env", identityClientSecretEnv)
		}
		return nil, nil, nil
	}
	secret := os.Getenv(identityClientSecretEnv)
	if secret == "" {
		logger.Warn("the bundled server's identity service is named, but its client secret isn't set; mailboxes keep their passwords", "env", identityClientSecretEnv)
		return nil, nil, nil
	}
	client, err := identity.NewClient(b.config.Identity.URL, b.config.Identity.ClientID, secret)
	if err != nil {
		return nil, nil, fmt.Errorf("bundled server identity service: %w", err)
	}
	store := &identityStore{keyring: keyring}
	tokens := identity.NewTokens(client, store, identity.WithLogger(logger), identity.WithVisitor(visitor))
	logger.Info("mailboxes on the bundled server sign in with tokens", "identity", b.config.Identity.URL, "clientId", b.config.Identity.ClientID)
	return tokens, store, nil
}

// visitor is who a request comes from, for a stored password traded during
// it; none outside a request.
func visitor(ctx context.Context) (netip.Addr, string) {
	c := auth.SignInClientFrom(ctx)
	return c.Address, c.UserAgent
}

// Load returns the account's session, or the password it still keeps, to be
// traded once.
func (s *identityStore) Load(ctx context.Context, userID, accountID string) (identity.Held, error) {
	if s.store == nil {
		return identity.Held{}, errors.New("no database")
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return identity.Held{}, err
	}
	switch {
	case account.SignsInWithTokens():
		refresh, err := s.keyring.Open(account.IdentityRefreshEncrypted, auth.IdentityRefreshColumn.AD(account.ID))
		if err != nil {
			return identity.Held{}, fmt.Errorf("account %q: opening the refresh token: %w", accountID, err)
		}
		return identity.Held{RefreshToken: string(refresh), SessionID: account.IdentitySessionID}, nil
	case !account.IsProvider() && len(account.IMAPSecretEncrypted) > 0:
		password, err := s.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return identity.Held{}, fmt.Errorf("account %q: opening the stored password: %w", accountID, err)
		}
		return identity.Held{Username: account.IMAPUsername, Password: string(password)}, nil
	default:
		return identity.Held{}, fmt.Errorf("account %q has no session or password", accountID)
	}
}

// Save keeps g: the session's new refresh token, or after a trade the new
// session in place of the stored password, which is deleted, provided it is
// still the one traded.
func (s *identityStore) Save(ctx context.Context, userID, accountID string, from identity.Held, g identity.Grant) error {
	if s.store == nil {
		return errors.New("no database")
	}
	sealed, err := s.keyring.Seal([]byte(g.RefreshToken), auth.IdentityRefreshColumn.AD(accountID))
	if err != nil {
		return fmt.Errorf("account %q: sealing the refresh token: %w", accountID, err)
	}
	if from.Password == "" {
		err = s.store.RotateIdentityRefresh(ctx, userID, accountID, from.SessionID, sealed)
	} else {
		var account auth.MailAccount
		account, err = s.store.GetMailAccount(ctx, userID, accountID)
		if err == nil {
			// The same sealed bytes, so a password stored meanwhile keeps
			// its row: the trade was for the old one.
			err = s.store.SwitchMailAccountToIdentity(ctx, userID, accountID, sealed, g.SessionID, s.stillHeld(account, from.Password))
		}
	}
	if errors.Is(err, auth.ErrMailAccountNotFound) {
		return fmt.Errorf("account %q: %w: %w", accountID, identity.ErrStale, err)
	}
	return err
}

// stillHeld is the account's sealed IMAP password when it is still password,
// else a value no row holds: one that doesn't open isn't the one traded.
func (s *identityStore) stillHeld(account auth.MailAccount, password string) []byte {
	if account.SignsInWithTokens() || account.IsProvider() || len(account.IMAPSecretEncrypted) == 0 {
		return []byte{0}
	}
	stored, err := s.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil || string(stored) != password {
		return []byte{0}
	}
	return account.IMAPSecretEncrypted
}
