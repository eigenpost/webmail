package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/jackc/pgx/v5/pgxpool"
)

// secureCookies reports whether the session cookie's Secure attribute
// should be set, read from EIGENPOST_COOKIE_SECURE (default true -- any real
// deployment MUST leave this at the default). Set to "false" only for
// local development, where the frontend is served over plain HTTP (e.g.
// a Vite dev server on http://localhost): browsers silently discard a
// Secure cookie set over a non-HTTPS response, which otherwise makes every
// login appear to succeed while every subsequent request comes back
// unauthenticated.
func secureCookies() bool {
	return os.Getenv("EIGENPOST_COOKIE_SECURE") != "false"
}

// setupAuth opens the pgx connection pool (EIGENPOST_DATABASE_URL) and
// constructs the auth.Service, sealing secrets with keyring and signing
// access tokens with a key from EIGENPOST_MASTER_KEY. Missing/invalid configuration is
// logged as a warning, not fatal -- mirroring this project's existing
// degrade-gracefully convention for the IMAP/SMTP/Sieve account wiring this
// supersedes: the process keeps running and /healthz keeps working, only
// the authenticated routes are left unmounted.
func setupAuth(logger *slog.Logger, keyring *secrets.Keyring, locateSieve auth.SieveLocator, opts ...auth.ServiceOption) (pool *pgxpool.Pool, service auth.Service, store auth.Store, tokens *auth.TokenSigner, sieveFinder *auth.SieveFinder, ok bool) {
	dbURL := os.Getenv("EIGENPOST_DATABASE_URL")
	if dbURL == "" {
		logger.Warn("EIGENPOST_DATABASE_URL not set; auth/account/IMAP/SMTP/Sieve routes will not be mounted")
		return nil, nil, nil, nil, nil, false
	}

	tokens, err := auth.NewTokenSignerFromEnv()
	if err != nil {
		// Never log the raw EIGENPOST_MASTER_KEY value or err's underlying
		// detail beyond auth.NewTokenSignerFromEnv's own already-safe
		// message (it never includes the key itself).
		logger.Warn("could not derive the access-token key from EIGENPOST_MASTER_KEY; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, nil, false
	}

	connectCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err = pgxpool.New(connectCtx, dbURL)
	if err != nil {
		logger.Warn("could not open database connection pool; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, nil, false
	}
	if err := pool.Ping(connectCtx); err != nil {
		pool.Close()
		logger.Warn("database not reachable; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, nil, false
	}

	pgStore := auth.NewPostgresStore(pool)
	finder := auth.NewSieveFinder(pgStore, locateSieve)
	svc := auth.NewService(pgStore, keyring, tokens, append(opts, auth.WithSieveFinder(finder))...)

	logger.Info("connected to auth database")
	return pool, svc, pgStore, tokens, finder, true
}

// connectionCloser is the auth.ConnectionCloser for logout, account
// removal and credential updates: it ends the live watches first, so none
// reconnects with the old credentials, then closes the pool's sessions and
// the kept ManageSieve connections. Each runs even if one before fails.
type connectionCloser struct {
	hub   auth.ConnectionCloser // nil until the hub exists
	pool  auth.ConnectionCloser
	sieve auth.ConnectionCloser // nil until the Sieve routes exist
	// statuses, when set, forgets an account's credential status whenever
	// its connections are closed: the auth service closes them after every
	// change it makes to the stored password or status.
	statuses *credentialStatuses
	// grants, when set, drops a provider account's access token likewise, so
	// a new grant is read at the next sign-in.
	grants *provider.Tokens
	// identity, when set, drops a bundled mailbox's access token likewise,
	// so a new session or password is read at the next sign-in.
	identity *identity.Tokens
}

func (c *connectionCloser) CloseAccount(ctx context.Context, accountID string) error {
	err := c.close(func(cc auth.ConnectionCloser) error { return cc.CloseAccount(ctx, accountID) })
	if c.statuses != nil {
		c.statuses.forget(accountID)
	}
	if c.grants != nil {
		c.grants.Forget(accountID)
	}
	if c.identity != nil {
		c.identity.Forget(accountID)
	}
	return err
}

func (c *connectionCloser) CloseUser(ctx context.Context, userID string) error {
	return c.close(func(cc auth.ConnectionCloser) error { return cc.CloseUser(ctx, userID) })
}

func (c *connectionCloser) close(do func(auth.ConnectionCloser) error) error {
	var errs []error
	for _, cc := range []auth.ConnectionCloser{c.hub, c.pool, c.sieve} {
		if cc == nil {
			continue
		}
		if err := do(cc); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
