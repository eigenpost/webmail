package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/imapio/imapio/backend/internal/api"
	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/pool"
	"github.com/imapio/imapio/backend/internal/live"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// --- Account Management wiring (tasks.md T022) ---
	//
	// Every IMAP/SMTP/Sieve route below is backed by a per-authenticated-
	// person, per-account resolver over the auth store; IMAP connections come
	// from the connection pool (specs/010) unless IMAPIO_IMAP_POOL=off.
	//
	// Failure to set up the database/encryption prerequisites degrades
	// gracefully: a warning is logged, and only the auth-dependent routes are
	// left unmounted -- /healthz keeps working either way.
	// --- Persistent IMAP connections (specs/010) ---
	//
	// With the pool on (the default), resolveIMAPEngine below lends a
	// logged-in session per request instead of connecting and logging in
	// every time, and the auth service closes an account's sessions when its
	// credentials change, it is removed, or its user logs out.
	// IMAPIO_IMAP_POOL=off keeps the connection-per-request path (FR-010).
	poolCfg, err := pool.ConfigFromEnv()
	if err != nil {
		logger.Warn("invalid IMAP pool settings; using the defaults", "error", err)
		poolCfg = pool.DefaultConfig()
	}
	// credentialStore is set once setupAuth succeeds, before the server
	// starts; the pool's login hook only runs during requests.
	var credentialStore auth.Store
	var imapPool *pool.Pool
	var hub *live.Hub
	var authOpts []auth.ServiceOption
	if poolCfg.Enabled {
		poolCfg.Logger = logger
		// Every login the pool performs -- for a request, a reconnect or a
		// replacement -- keeps the account's credential status current.
		poolCfg.OnLogin = func(userID, accountID string, err error) {
			recordLoginResult(logger, credentialStore, userID, accountID, err, "")
		}
		imapPool = pool.New(poolCfg)
		authOpts = append(authOpts, auth.WithConnectionCloser(imapPool))
		logger.Info("imap connection pool on", "perAccount", poolCfg.PerAccount, "maxTotal", poolCfg.MaxTotal, "idleTimeout", poolCfg.IdleTimeout.String())
	} else {
		logger.Info("imap connection pool off: one connection per request (IMAPIO_IMAP_POOL=off)")
	}

	dbPool, authService, store, encryptor, ok := setupAuth(logger, authOpts...)
	if ok {
		// dbPool is closed explicitly at the end of main, after the HTTP
		// server and the IMAP pool: a defer would be skipped by os.Exit.
		credentialStore = store

		mux.Handle("/api/v1/auth/", api.NewAuthHandlers(authService, secureCookies()))

		// --- Two-factor authentication wiring (tasks.md T040) ---
		//
		// Every 2FA endpoint the caller manages for their own account
		// (enroll/verify/disable/regenerate) requires RequireAccessToken,
		// same as GET/POST /api/v1/accounts above -- auth.Service's own
		// methods are scoped to the authenticated userID (research.md §7).
		// RequireSession remains mounted only on GET /api/v1/auth/session
		// (registered inside NewAuthHandlers) -- the two-tier auth design's
		// deliberate exception, since that endpoint is the sole means of
		// refreshing an access token and so must stay cookie-authenticated.
		// POST /api/v1/auth/login/2fa is deliberately NOT wrapped here: it
		// authenticates via the pending-login token carried in its own
		// request body (contracts/auth-api.md), not a session cookie, and
		// is registered inside NewAuthHandlers alongside login/logout/
		// session instead.
		twoFactorHandler := api.RequireAccessToken(encryptor)(api.NewTwoFactorHandlers(authService))
		mux.Handle("POST /api/v1/auth/2fa/enroll", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/verify", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/disable", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/recovery-codes/regenerate", twoFactorHandler)

		// --- Account management wiring (tasks.md T027) ---
		//
		// GET/POST /api/v1/accounts and DELETE /api/v1/accounts/{accountID}
		// need only RequireAccessToken, not the RequireAccountOwnership check
		// below: auth.Service.ListAccounts/AddAccount/RemoveAccount are
		// already scoped/owner-checked internally (research.md §7;
		// RemoveAccount's own store.GetMailAccount(ctx, userID, accountID)
		// call is the ownership check for DELETE). Registered as precise,
		// non-subtree patterns (matching contracts/rest-api.md's existing
		// coexistence pattern for "POST .../messages" and ".../sieve/"
		// alongside the broader "/api/v1/accounts/" IMAP subtree below):
		// "GET|POST /api/v1/accounts" (no trailing slash) only matches that
		// exact literal path, and "DELETE /api/v1/accounts/{accountID}" is
		// a distinct method+pattern from every GET pattern the IMAP subtree
		// registers one level deeper, so none of these collide.
		// PUT .../credentials (tasks.md T033) needs no
		// RequireAccountOwnership wrapping either -- Service.
		// UpdateCredentials is itself scoped to (userID, accountID)
		// (contracts/auth-engine.go.md), exactly like AddAccount/
		// RemoveAccount above.
		accountsHandler := api.RequireAccessToken(encryptor)(api.NewAccountsHandlers(authService))
		mux.Handle("GET /api/v1/accounts", accountsHandler)
		mux.Handle("POST /api/v1/accounts", accountsHandler)
		mux.Handle("DELETE /api/v1/accounts/{accountID}", accountsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/credentials", accountsHandler)

		// --- Administrator recovery wiring (tasks.md T045) ---
		//
		// Both admin endpoints need only RequireAccessToken, same reasoning
		// as the account-management routes above: auth.Service.
		// AdminDisableTwoFactor/ListRecoveryActions themselves re-verify the
		// caller's administrator role (contracts/auth-engine.go.md,
		// ErrNotAdministrator) rather than trusting anything derived here,
		// so no separate "require administrator" middleware exists --
		// admin_handlers.go's own error mapping is the only enforcement
		// point needed at this layer.
		adminHandler := api.RequireAccessToken(encryptor)(api.NewAdminHandlers(authService))
		mux.Handle("POST /api/v1/admin/users/{userID}/2fa/disable", adminHandler)
		mux.Handle("GET /api/v1/admin/recovery-actions", adminHandler)

		// --- First-administrator bootstrap (tasks.md T046) ---
		//
		// FR-017 deliberately leaves IsAdministrator non-self-service --
		// plan.md's Complexity Tracking / data-model.md's "User" notes this
		// as an implementation detail left to tasks.md: an operator-set env
		// var promoting one already-existing User to administrator on
		// startup. Best-effort and non-fatal, matching this function's
		// existing degrade-gracefully convention -- a failure here must
		// never prevent the server from starting.
		if bootstrapAdminUsername := os.Getenv("IMAPIO_BOOTSTRAP_ADMIN_EMAIL"); bootstrapAdminUsername != "" {
			bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 10*time.Second)
			promoted, err := store.PromoteAdministratorByIMAPUsername(bootstrapCtx, bootstrapAdminUsername)
			bootstrapCancel()
			if err != nil {
				logger.Warn("IMAPIO_BOOTSTRAP_ADMIN_EMAIL: failed to promote administrator", "error", err)
			} else if !promoted {
				logger.Warn("IMAPIO_BOOTSTRAP_ADMIN_EMAIL set but no matching User was found (they must log in at least once first)")
			} else {
				logger.Info("IMAPIO_BOOTSTRAP_ADMIN_EMAIL: promoted matching User to administrator")
			}
		}

		// accountCache bridges RequireAccountOwnership's already
		// owner-scoped Mail Account fetch (research.md §7: every Store
		// query for a Mail Account is parameterized by owning User ID) to
		// the SMTP/Sieve resolveConfig closures, whose signature
		// (func(accountID string) (Config, error), established by feature
		// 002's NewSmtpHandlers/NewSieveHandlers) has no way to receive
		// ctx or the caller's User ID directly. Populated by the
		// ownership-check closure immediately before the request reaches
		// the handler, and consumed (popped) exactly once by the
		// corresponding resolveConfig call for that same request -- this
		// keeps every actual Mail Account lookup owner-scoped, with the
		// cache serving purely as an in-process hand-off, not a second,
		// unscoped lookup path. (The IMAP resolver below needs no such
		// bridge: T021 changed NewImapHandlers's resolver to accept ctx
		// directly, so it re-derives the caller's User ID from context and
		// queries Store itself.)
		accountCache := newAccountCache()

		checkOwnership := func(ctx context.Context, ownerUserID, accountID string) error {
			account, err := store.GetMailAccount(ctx, ownerUserID, accountID)
			if err != nil {
				return err
			}
			accountCache.put(accountID, account)
			return nil
		}

		requireAuth := func(h http.Handler) http.Handler {
			return api.RequireAccessToken(encryptor)(api.RequireAccountOwnership(checkOwnership)(h))
		}

		// resolveIMAPConfig looks up the caller's account and its IMAP
		// settings; shared by the request resolver and the live-events
		// stream below.
		resolveIMAPConfig := func(ctx context.Context, accountID string) (auth.User, auth.MailAccount, imap.SessionConfig, error) {
			user, ok := api.UserFromContext(ctx)
			if !ok {
				return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, fmt.Errorf("auth: no authenticated user in request context")
			}
			account, err := store.GetMailAccount(ctx, user.ID, accountID)
			if err != nil {
				return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, err
			}
			secret, err := encryptor.Decrypt(account.IMAPSecretEncrypted)
			if err != nil {
				return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, err
			}
			return user, account, imap.SessionConfig{
				AccountID: account.ID,
				Host:      account.IMAPHost,
				Port:      account.IMAPPort,
				TLSMode:   account.IMAPTLSMode,
				Username:  account.IMAPUsername,
				Secret:    string(secret),
			}, nil
		}

		resolveIMAPEngine := func(ctx context.Context, accountID string) (imap.Engine, error) {
			user, account, cfg, err := resolveIMAPConfig(ctx, accountID)
			if err != nil {
				return nil, err
			}

			if imapPool != nil {
				lease, err := imapPool.Lease(ctx, user.ID, cfg)
				if err != nil {
					return nil, err
				}
				return lease, nil
			}

			sess := &imap.Session{Logger: logger}
			err = sess.Connect(ctx, cfg)
			recordLoginResult(logger, store, user.ID, accountID, err, account.CredentialStatus)
			if err != nil {
				return nil, err
			}
			return sess, nil
		}
		// Deferred previews fetch over several pooled sessions at once.
		var imapOpts []api.ImapHandlersOption
		if imapPool != nil {
			imapOpts = append(imapOpts, api.WithPreviewParallelism(api.PoolPreviewParallelism(imapPool)))
		}
		mux.Handle("/api/v1/accounts/", requireAuth(api.NewImapHandlers(resolveIMAPEngine, imapOpts...)))

		// --- Live updates (specs/010 P2) ---
		//
		// One hub watches the folders open in browsers, on watch sessions
		// from the pool; with the pool off the endpoint answers 404
		// unsupported_extension.
		var liveEvents api.LiveEvents
		if imapPool != nil {
			liveCfg, err := live.ConfigFromEnv()
			if err != nil {
				logger.Warn("invalid live-update settings; using the defaults", "error", err)
				liveCfg = live.Config{}
			}
			hub = live.NewHub(liveCfg, imapPool, logger)
			liveEvents = hub
		}
		resolveLiveConfig := func(ctx context.Context, accountID string) (string, imap.SessionConfig, error) {
			user, _, cfg, err := resolveIMAPConfig(ctx, accountID)
			return user.ID, cfg, err
		}
		mux.Handle("GET /api/v1/accounts/{accountID}/events", requireAuth(api.NewEventsHandler(liveEvents, resolveLiveConfig)))

		// specs/009-drafts-backend: one AccountLocks shared by the draft
		// endpoints and the send endpoint's draft removal, so a send and a
		// concurrent autosave of the same draft are ordered (research.md §5).
		draftLocks := api.NewAccountLocks()
		draftsHandler := requireAuth(api.NewDraftHandlers(resolveIMAPEngine, draftLocks))
		mux.Handle("POST /api/v1/accounts/{accountID}/drafts", draftsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)
		mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)

		resolveSMTPConfig := func(accountID string) (smtp.SMTPConfig, error) {
			account, ok := accountCache.pop(accountID)
			if !ok {
				return smtp.SMTPConfig{}, fmt.Errorf("auth: account %q was not resolved by the ownership check", accountID)
			}
			if account.SMTPHost == nil || account.SMTPUsername == nil || account.SMTPSecretEncrypted == nil {
				return smtp.SMTPConfig{}, fmt.Errorf("auth: account %q has no SMTP configuration", accountID)
			}
			secret, err := encryptor.Decrypt(account.SMTPSecretEncrypted)
			if err != nil {
				return smtp.SMTPConfig{}, err
			}
			tlsMode := account.IMAPTLSMode
			if account.SMTPTLSMode != nil {
				tlsMode = *account.SMTPTLSMode
			}
			port := 0
			if account.SMTPPort != nil {
				port = *account.SMTPPort
			}
			return smtp.SMTPConfig{
				AccountID: account.ID,
				Host:      *account.SMTPHost,
				Port:      port,
				TLSMode:   tlsMode,
				Username:  *account.SMTPUsername,
				Secret:    string(secret),
			}, nil
		}
		sender := &smtp.Client{Logger: logger}
		mux.Handle("POST /api/v1/accounts/{accountID}/messages", requireAuth(api.NewSmtpHandlers(sender, resolveSMTPConfig, resolveIMAPEngine, draftLocks)))

		resolveSieveConfig := func(accountID string) (sieve.SieveConfig, error) {
			account, ok := accountCache.pop(accountID)
			if !ok {
				return sieve.SieveConfig{}, fmt.Errorf("auth: account %q was not resolved by the ownership check", accountID)
			}
			if account.SieveHost == nil || account.SieveUsername == nil || account.SieveSecretEncrypted == nil {
				return sieve.SieveConfig{}, config.ErrSieveNotConfigured
			}
			secret, err := encryptor.Decrypt(account.SieveSecretEncrypted)
			if err != nil {
				return sieve.SieveConfig{}, err
			}
			tlsMode := account.IMAPTLSMode
			if account.SieveTLSMode != nil {
				tlsMode = *account.SieveTLSMode
			}
			port := 0
			if account.SievePort != nil {
				port = *account.SievePort
			}
			return sieve.SieveConfig{
				AccountID: account.ID,
				Host:      *account.SieveHost,
				Port:      port,
				TLSMode:   tlsMode,
				Username:  *account.SieveUsername,
				Secret:    string(secret),
			}, nil
		}
		manager := &sieve.Client{Logger: logger}
		mux.Handle("/api/v1/accounts/{accountID}/sieve/", requireAuth(api.NewSieveHandlers(manager, resolveSieveConfig)))
	}

	addr := os.Getenv("IMAPIO_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	srv := api.NewServer(addr, api.WithCORS(mux))

	if hub != nil {
		// Live-event streams never finish by themselves, so Shutdown would
		// wait for them until it times out: ending the watches ends them.
		srv.RegisterOnShutdown(hub.Close)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("starting server", "addr", addr)
		serveErr <- srv.ListenAndServe()
	}()

	exitCode := 0
	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err := <-serveErr:
		if err != nil {
			logger.Error("server error", "error", err)
			exitCode = 1
		}
	}

	// Stop accepting, cancel every in-flight request's context, then wait
	// (bounded) for the handlers to unwind.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		exitCode = 1
	}
	cancel()

	// Then the IMAP pool (LOGOUT on idle sessions; leased ones close as
	// they come back), then the database. Both always run before exiting.
	if imapPool != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := imapPool.Close(closeCtx); err != nil {
			logger.Warn("closing IMAP connections timed out", "error", err)
		}
		closeCancel()
	}
	if dbPool != nil {
		dbPool.Close()
	}

	if exitCode != 0 {
		stop()
		os.Exit(exitCode)
	}
}

// setupAuth opens the pgx connection pool (IMAPIO_DATABASE_URL) and
// constructs the auth.Service (IMAPIO_MASTER_KEY, via crypto.go's
// NewEncryptorFromEnv), per tasks.md T022. Missing/invalid configuration is
// logged as a warning, not fatal -- mirroring this project's existing
// degrade-gracefully convention for the IMAP/SMTP/Sieve account wiring this
// supersedes: the process keeps running and /healthz keeps working, only
// the authenticated routes are left unmounted.
// secureCookies reports whether the session cookie's Secure attribute
// should be set, read from IMAPIO_COOKIE_SECURE (default true -- any real
// deployment MUST leave this at the default). Set to "false" only for
// local development, where the frontend is served over plain HTTP (e.g.
// a Vite dev server on http://localhost): browsers silently discard a
// Secure cookie set over a non-HTTPS response, which otherwise makes every
// login appear to succeed while every subsequent request comes back
// unauthenticated.
func secureCookies() bool {
	return os.Getenv("IMAPIO_COOKIE_SECURE") != "false"
}

func setupAuth(logger *slog.Logger, opts ...auth.ServiceOption) (pool *pgxpool.Pool, service auth.Service, store auth.Store, encryptor *auth.Encryptor, ok bool) {
	dbURL := os.Getenv("IMAPIO_DATABASE_URL")
	if dbURL == "" {
		logger.Warn("IMAPIO_DATABASE_URL not set; auth/account/IMAP/SMTP/Sieve routes will not be mounted")
		return nil, nil, nil, nil, false
	}

	encryptor, err := auth.NewEncryptorFromEnv()
	if err != nil {
		// Never log the raw IMAPIO_MASTER_KEY value or err's underlying
		// detail beyond auth.NewEncryptorFromEnv's own already-safe
		// message (it never includes the key/plaintext itself).
		logger.Warn("could not construct secret encryptor from IMAPIO_MASTER_KEY; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, false
	}

	connectCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err = pgxpool.New(connectCtx, dbURL)
	if err != nil {
		logger.Warn("could not open database connection pool; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, false
	}
	if err := pool.Ping(connectCtx); err != nil {
		pool.Close()
		logger.Warn("database not reachable; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
		return nil, nil, nil, nil, false
	}

	pgStore := auth.NewPostgresStore(pool)
	svc := auth.NewService(pgStore, encryptor, opts...)

	logger.Info("connected to auth database")
	return pool, svc, pgStore, encryptor, true
}

// accountCache is the small, mutex-protected, single-use hand-off described
// on its one call site above (mux.Handle wiring in main()).
type accountCache struct {
	mu   sync.Mutex
	byID map[string]auth.MailAccount
}

func newAccountCache() *accountCache {
	return &accountCache{byID: make(map[string]auth.MailAccount)}
}

func (c *accountCache) put(accountID string, account auth.MailAccount) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byID[accountID] = account
}

func (c *accountCache) pop(accountID string) (auth.MailAccount, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	account, ok := c.byID[accountID]
	if ok {
		delete(c.byID, accountID)
	}
	return account, ok
}

// recordLoginResult keeps a Mail Account's credential status in step with
// live logins (data-model.md's ok <-> needs_update transitions, FR-009): a
// login the server rejects (imap.ErrReauthRequired, as opposed to an
// infrastructure failure) marks the stored secret stale, and any successful
// login clears a previously set needs_update. known is the account's status
// when the caller already has it, or "" to look it up. Best-effort: a
// failure to write the status is logged and never masks the login result.
func recordLoginResult(logger *slog.Logger, store auth.Store, userID, accountID string, loginErr error, known string) {
	if store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var reauth *imap.ErrReauthRequired
	switch {
	case errors.As(loginErr, &reauth):
		if err := store.SetMailAccountCredentialStatus(ctx, userID, accountID, auth.CredentialStatusNeedsUpdate); err != nil {
			logger.Warn("failed to mark mail account needs_update after a reauth-required connect failure", "accountId", accountID, "error", err)
		}
	case loginErr == nil:
		status := known
		if status == "" {
			account, err := store.GetMailAccount(ctx, userID, accountID)
			if err != nil {
				logger.Warn("failed to read mail account credential status after a successful connect", "accountId", accountID, "error", err)
				return
			}
			status = account.CredentialStatus
		}
		if status == auth.CredentialStatusNeedsUpdate {
			if err := store.SetMailAccountCredentialStatus(ctx, userID, accountID, auth.CredentialStatusOK); err != nil {
				logger.Warn("failed to reset mail account credential status to ok after a successful connect", "accountId", accountID, "error", err)
			}
		}
	}
}
