package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/imapio/imapio/backend/internal/api"
	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/brand"
	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/discovery"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/pool"
	"github.com/imapio/imapio/backend/internal/live"
	"github.com/imapio/imapio/backend/internal/push"
	"github.com/imapio/imapio/backend/internal/schedule"
	"github.com/imapio/imapio/backend/internal/secrets"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
	"github.com/imapio/imapio/backend/internal/web"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	// `imapio config ...` edits the operator configuration and exits
	// (specs/016 R9); anything else starts the server.
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(config.RunCommand(os.Args[2:], os.Stdout, os.Stderr, os.Getenv("IMAPIO_CONFIG")))
	}
	// `server keys ...` manages the keyset for stored secrets, and exits.
	if len(os.Args) > 1 && os.Args[1] == "keys" {
		os.Exit(runKeysCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `imapio invite ...` runs on the server, for the operator, and exits.
	if len(os.Args) > 1 && isInviteCommand(os.Args[1]) {
		os.Exit(runInviteCommand(os.Args[1:], os.Stdout, os.Stderr))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// The keyset seals every stored secret. Without it nothing stored can be
	// read or written, so the server doesn't start.
	keyring, err := secrets.FromEnv()
	if err != nil {
		logger.Error("could not load the keyset (IMAPIO_KEYSET_FILE)", "error", err)
		os.Exit(1)
	}

	// --- Operator configuration ---
	//
	// Read once, before anything else: an invalid file stops start-up.
	// operatorConfig is immutable; the resolver, the dial policy and the
	// access checks take it.
	operatorConfig, err := loadOperatorConfig(logger, os.Getenv("IMAPIO_CONFIG"))
	if err != nil {
		logger.Error("invalid operator configuration (IMAPIO_CONFIG)", "error", err)
		os.Exit(1)
	}
	logger.Info("operator configuration loaded", "path", os.Getenv("IMAPIO_CONFIG"), "signInRestricted", operatorConfig.SignInRestricted())

	// One resolver (configuration, then discovery, cached per domain) for
	// every sign-in, and one dial policy for every mail-server connection:
	// hosts the configuration doesn't name go through the guarded dialer
	// (specs/016 R3).
	resolver := discovery.New(operatorConfig, discovery.WithLogger(logger))
	dialFor := dialPolicy(operatorConfig, discovery.NewSafeDialer(nil).DialContext)

	// Set once the database is up, before the server starts. Without a database the
	// server runs degraded on purpose, so only a database it has can fail this.
	var healthDB *pgxpool.Pool

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if healthDB != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := healthDB.Ping(ctx); err != nil {
				logger.Warn("healthz: database not answering", "error", err)
				http.Error(w, "database not answering", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("ok")); err != nil {
			logger.Debug("healthz: write response", "error", err)
		}
	})

	// --- Account Management wiring ---
	//
	// Every IMAP/SMTP/Sieve route below is backed by a per-authenticated-
	// person, per-account resolver over the auth store; IMAP connections come
	// from the connection pool unless IMAPIO_IMAP_POOL=off.
	//
	// Failure to set up the database/encryption prerequisites degrades
	// gracefully: a warning is logged, and only the auth-dependent routes are
	// left unmounted -- /healthz keeps working either way.
	// --- Persistent IMAP connections ---
	//
	// With the pool on (the default), resolveIMAPEngine below lends a
	// logged-in session per request instead of connecting and logging in
	// every time, and the auth service closes an account's sessions when its
	// credentials change, it is removed, or its user logs out.
	// IMAPIO_IMAP_POOL=off keeps the connection-per-request path.
	poolCfg, err := pool.ConfigFromEnv()
	if err != nil {
		logger.Warn("invalid IMAP pool settings; using the defaults", "error", err)
		poolCfg = pool.DefaultConfig()
	}
	var imapPool *pool.Pool
	var hub *live.Hub
	// pushManager watches the mail of people with a push device; nil unless
	// the pool, the database and push are all on.
	var pushManager *push.Manager
	// scheduler sends scheduled messages; nil unless the database and the
	// pool are on.
	var scheduler *schedule.Scheduler
	// Work that outlives its request, such as mailing a reset link, stops with the server.
	jobs, stopJobs := context.WithCancel(context.Background())
	defer stopJobs()
	authOpts := []auth.ServiceOption{
		auth.WithServerResolver(resolver), auth.WithDialPolicy(dialFor), auth.WithSignInLists(operatorConfig),
		// Adding a mailbox checks the add-account lists; mailboxes already
		// added are not checked again.
		auth.WithAddAccountLists(operatorConfig),
		// Failed sign-ins and wrong two-factor codes are slowed per address
		// and per client IP; a limit with attempts 0 is off
		// and was warned about when the configuration loaded.
		auth.WithLimits(operatorConfig.Limits()),
		auth.WithBackground(jobs),
	}
	authOpts = append(authOpts, accountAccessOptions(operatorConfig, dialFor, logger)...)
	// closer ends live watches, then the pool's sessions, on logout,
	// account removal and credential updates; its hub is set below once
	// the hub exists, before the server starts.
	closer := &connectionCloser{}
	// statuses keeps each account's credential status in step with the
	// logins made with its stored password, and stops those logins while
	// the server refuses it. Its store is set once setupAuth succeeds,
	// before the server starts; the pool's login hook only runs during
	// requests.
	statuses := newCredentialStatuses(logger)
	if poolCfg.Enabled {
		poolCfg.Logger = logger
		// Every login the pool performs -- for a request, a watch, a probe,
		// a reconnect or a replacement -- goes through statuses.
		poolCfg.StartLogin = statuses.start
		imapPool = pool.New(poolCfg)
		closer.pool = imapPool
		closer.statuses = statuses
		authOpts = append(authOpts, auth.WithConnectionCloser(closer))
		logger.Info("imap connection pool on", "perAccount", poolCfg.PerAccount, "maxTotal", poolCfg.MaxTotal, "idleTimeout", poolCfg.IdleTimeout.String())
	} else {
		logger.Info("imap connection pool off: one connection per request (IMAPIO_IMAP_POOL=off)")
	}

	// sieveFinder fills in missing Sieve settings at sign-in, add-account
	// and an account's first Sieve request.
	dbPool, authService, store, tokens, sieveFinder, ok := setupAuth(logger, keyring, resolver, authOpts...)
	healthDB = dbPool
	if ok {
		// dbPool is closed explicitly at the end of main, after the HTTP
		// server and the IMAP pool: a defer would be skipped by os.Exit.
		statuses.store, statuses.keyring = store, keyring

		// A user's notification stream reads their choices again after
		// they change their preferences or accounts; hub is set below,
		// before the server starts, and stays nil with the pool off.
		// Push's stream for the user, ended by turning notifications off,
		// opens again so it sees whether they are back on.
		choicesChanged := api.AfterChange(func(userID string) {
			if hub != nil {
				hub.ChoicesChanged(userID)
			}
			if pushManager != nil {
				pushManager.Ensure(userID)
			}
		})

		// The client IP the limits count comes from X-Forwarded-For only on
		// connections from a trustProxy range.
		mux.Handle("/api/v1/auth/", api.NewAuthHandlers(authService, secureCookies(), api.WithTrustedProxies(operatorConfig.TrustedProxies()), api.WithBrands(operatorConfig.BrandFor)))

		// Every access-token request is checked against the sign-in lists
		// loaded at this start; a refused User's sessions end (specs/016
		// R5). Session lookups get the same check inside the auth service.
		accessCheck := api.AccessCheck{Lists: operatorConfig, Service: authService, SecureCookies: secureCookies()}

		// --- Two-factor authentication wiring ---
		//
		// Every 2FA endpoint the caller manages for their own account
		// (enroll/verify/disable/regenerate) requires RequireAccessToken,
		// same as GET/POST /api/v1/accounts above -- auth.Service's own
		// methods are scoped to the authenticated userID.
		// GET /api/v1/auth/session checks the session cookie itself
		// (registered inside NewAuthHandlers) -- the two-tier auth design's
		// deliberate exception, since that endpoint is the sole means of
		// refreshing an access token and so must stay cookie-authenticated.
		// POST /api/v1/auth/login/2fa is deliberately NOT wrapped here: it
		// authenticates via the pending-login token carried in its own
		// request body, not a session cookie, and
		// is registered inside NewAuthHandlers alongside login/logout/
		// session instead.
		twoFactorHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewTwoFactorHandlers(authService, operatorConfig.TrustedProxies()...))
		mux.Handle("POST /api/v1/auth/2fa/enroll", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/verify", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/disable", twoFactorHandler)
		mux.Handle("POST /api/v1/auth/2fa/recovery-codes/regenerate", twoFactorHandler)

		// Changing a password is the caller's own, like two-factor above.
		accountAccessHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewAccountAccessHandlers(authService, operatorConfig.TrustedProxies()...))
		mux.Handle("GET /api/v1/auth/password", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/password", accountAccessHandler)
		mux.Handle("GET /api/v1/auth/verify", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/verify", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/verify/email", accountAccessHandler)
		mux.Handle("GET /api/v1/auth/recovery-address", accountAccessHandler)
		mux.Handle("PUT /api/v1/auth/recovery-address", accountAccessHandler)
		// Signed out: forgetting a password, and the links Imapio mails.
		accountRecoveryHandler := api.NewAccountRecoveryHandlers(authService, secureCookies(), operatorConfig.TrustedProxies()...)
		mux.Handle("GET /api/v1/auth/options", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/password/forgot", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/password/reset", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/recovery-address/confirm", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/invitations/accept", accountRecoveryHandler)

		// --- Account management wiring ---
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
		// PUT .../credentials needs no
		// RequireAccountOwnership wrapping either -- Service.
		// UpdateCredentials is itself scoped to (userID, accountID)
		// (contracts/auth-engine.go.md), exactly like AddAccount/
		// RemoveAccount above.
		correspondentsCache := api.NewCorrespondentsCache()
		conversationIndexes := api.NewConversationIndexes()
		accountChanged := func(accountID string) {
			correspondentsCache.Forget(accountID)
			conversationIndexes.Forget(accountID)
		}
		accountsHandler := api.RequireAccessToken(tokens, accessCheck)(choicesChanged(api.NewAccountsHandlers(authService, api.WithAccountChanged(accountChanged))))
		mux.Handle("GET /api/v1/accounts", accountsHandler)
		mux.Handle("POST /api/v1/accounts", accountsHandler)
		mux.Handle("DELETE /api/v1/accounts/{accountID}", accountsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/credentials", accountsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/password", accountsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/signature-defaults", accountsHandler)

		// --- Administrator recovery wiring ---
		//
		// Both admin endpoints need only RequireAccessToken, same reasoning
		// as the account-management routes above: auth.Service.
		// AdminDisableTwoFactor/ListRecoveryActions themselves re-verify the
		// caller's administrator role (contracts/auth-engine.go.md,
		// ErrNotAdministrator) rather than trusting anything derived here,
		// so no separate "require administrator" middleware exists --
		// admin_handlers.go's own error mapping is the only enforcement
		// point needed at this layer.
		adminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewAdminHandlers(authService))
		mux.Handle("POST /api/v1/admin/users/{userID}/2fa/disable", adminHandler)
		mux.Handle("GET /api/v1/admin/recovery-actions", adminHandler)
		invitationsHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewInvitationHandlers(authService, operatorConfig.InvitationDomains))
		mux.Handle("GET /api/v1/admin/invitations", invitationsHandler)
		mux.Handle("POST /api/v1/admin/invitations", invitationsHandler)
		mux.Handle("POST /api/v1/admin/invitations/{id}/resend", invitationsHandler)
		mux.Handle("DELETE /api/v1/admin/invitations/{id}", invitationsHandler)

		// --- Trusted senders ---
		//
		// Per signed-in User, not per mail account, so RequireAccessToken
		// alone: the Store methods are scoped to the token's User.
		trustedSendersHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewTrustedSendersHandlers(store))
		mux.Handle("GET /api/v1/trusted-senders", trustedSendersHandler)
		mux.Handle("POST /api/v1/trusted-senders", trustedSendersHandler)
		mux.Handle("DELETE /api/v1/trusted-senders/{address}", trustedSendersHandler)

		// --- Contacts ---
		//
		// Per signed-in User, like trusted senders: the address book is the person's own.
		contactsHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewContactsHandlers(contactsSource(operatorConfig, store, keyring, dbPool)))
		for _, route := range []string{
			"GET /api/v1/contacts/source", "GET /api/v1/contacts", "POST /api/v1/contacts",
			"PUT /api/v1/contacts/{id}", "DELETE /api/v1/contacts/{id}",
			"POST /api/v1/contacts/import", "GET /api/v1/contacts/export",
		} {
			mux.Handle(route, contactsHandler)
		}

		// --- Signatures ---
		//
		// Per signed-in User like trusted senders: RequireAccessToken alone,
		// the Store methods are scoped to the token's User.
		signaturesHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewSignaturesHandlers(store))
		mux.Handle("GET /api/v1/signatures", signaturesHandler)
		mux.Handle("POST /api/v1/signatures", signaturesHandler)
		mux.Handle("PUT /api/v1/signatures/{id}", signaturesHandler)
		mux.Handle("DELETE /api/v1/signatures/{id}", signaturesHandler)

		// --- Preferences ---
		//
		// Per signed-in User like trusted senders: RequireAccessToken alone,
		// the Store methods are scoped to the token's User.
		preferencesHandler := api.RequireAccessToken(tokens, accessCheck)(choicesChanged(api.NewPreferencesHandlers(store)))
		mux.Handle("GET /api/v1/preferences", preferencesHandler)
		mux.Handle("PATCH /api/v1/preferences", preferencesHandler)

		// --- First-administrator bootstrap ---
		//
		// FR-017 deliberately leaves IsAdministrator non-self-service --
		// plan.md's Complexity Tracking / data-model.md's "User" notes this
		// as an implementation detail left to tasks.md: an operator-set env
		// var promoting one already-existing User to administrator on
		// startup. Best-effort and non-fatal, matching this function's
		// existing degrade-gracefully convention -- a failure here must
		// never prevent the server from starting.
		if bootstrapAdmin := os.Getenv("IMAPIO_BOOTSTRAP_ADMIN_EMAIL"); bootstrapAdmin != "" {
			if address, err := config.NormalizeAddress(bootstrapAdmin); err != nil {
				logger.Warn("IMAPIO_BOOTSTRAP_ADMIN_EMAIL is not an email address")
			} else {
				bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 10*time.Second)
				promoted, err := store.PromoteAdministratorByAddress(bootstrapCtx, address)
				bootstrapCancel()
				if err != nil {
					logger.Warn("IMAPIO_BOOTSTRAP_ADMIN_EMAIL: failed to promote administrator", "error", err)
				} else if !promoted {
					logger.Warn("IMAPIO_BOOTSTRAP_ADMIN_EMAIL set but nobody has signed in with that address yet")
				} else {
					logger.Info("IMAPIO_BOOTSTRAP_ADMIN_EMAIL: promoted matching User to administrator")
				}
			}
		}

		// RequireAccountOwnership resolves the caller's Mail Account with
		// an owner-scoped Store lookup and carries it in the request
		// context (api.AccountFromContext); the SMTP, Sieve and IMAP
		// resolvers below read it from there, so a request never depends
		// on state shared with another request.
		checkOwnership := api.AccountLookup(store.GetMailAccount)

		requireAuth := func(h http.Handler) http.Handler {
			return api.RequireAccessToken(tokens, accessCheck)(api.RequireAccountOwnership(checkOwnership)(h))
		}

		// resolveIMAPConfig returns the caller's account and its IMAP
		// settings; shared by the request resolver and the live-events
		// stream below. fresh forces a Store lookup instead of the account
		// the ownership middleware put in the request context: the live
		// stream outlives its request, so it reads current credentials.
		resolveIMAPConfig := func(ctx context.Context, accountID string, fresh bool) (auth.User, auth.MailAccount, imap.SessionConfig, error) {
			user, ok := api.UserFromContext(ctx)
			if !ok {
				return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, fmt.Errorf("auth: no authenticated user in request context")
			}
			account, ok := requestAccount(ctx, accountID)
			if fresh || !ok {
				var err error
				account, err = store.GetMailAccount(ctx, user.ID, accountID)
				if err != nil {
					return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, err
				}
			}
			cfg, err := imapSessionConfig(keyring, dialFor, account)
			if err != nil {
				return auth.User{}, auth.MailAccount{}, imap.SessionConfig{}, err
			}
			return user, account, cfg, nil
		}

		resolveIMAPEngine := func(ctx context.Context, accountID string) (imap.Engine, error) {
			user, account, cfg, err := resolveIMAPConfig(ctx, accountID, false)
			if err != nil {
				return nil, err
			}
			// The account was just read for this request: a stored password
			// the server refused isn't sent again.
			if account.CredentialStatus == auth.CredentialStatusNeedsUpdate {
				return nil, errStoredPasswordRefused
			}

			if imapPool != nil {
				lease, err := imapPool.Lease(ctx, user.ID, cfg)
				if err != nil {
					return nil, err
				}
				return lease, nil
			}

			// Without the pool nothing closes connections when the password
			// changes, so the status just read is the one to go by.
			statuses.seed(accountID, account.CredentialStatus)
			done, err := statuses.start(user.ID, cfg)
			if err != nil {
				return nil, err
			}
			sess := &imap.Session{Logger: logger}
			err = sess.Connect(ctx, cfg)
			if err == nil || ctx.Err() == nil {
				done(err)
			}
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
		if store != nil {
			imapOpts = append(imapOpts, api.WithAuthservID(authservFor(operatorConfig, store)))
		}
		mux.Handle("/api/v1/accounts/", requireAuth(api.NewImapHandlers(resolveIMAPEngine, imapOpts...)))

		// --- Live updates (specs/010 P2) ---
		//
		// One hub watches the folders open in browsers, on watch sessions
		// from the pool; with the pool off the endpoint answers 404
		// unsupported_extension.
		// --- Web Push ---
		//
		// Pushes need the hub's notifiers, so the pool, as well as push being
		// on. The device routes are mounted either way: with push off they
		// say so, and a browser can still remove its device.
		pushStore := push.NewStore(dbPool)
		pushConfig := api.PushConfig{
			Devices:     pushStore,
			CurrentUser: authService.CurrentUser,
			Origin:      pushOrigin(operatorConfig),
		}
		switch {
		case !operatorConfig.PushEnabled():
			logger.Info("push notifications off (push: false)")
		case imapPool == nil:
			logger.Info("push notifications off: they need the IMAP connection pool")
		default:
			keysCtx, keysCancel := context.WithTimeout(context.Background(), 10*time.Second)
			keys, err := pushKeys(keysCtx, pushStore, keyring)
			keysCancel()
			if err != nil {
				logger.Warn("push notifications off: reading the push keys failed", "error", err)
				break
			}
			pushManager = push.NewManager(pushStore, push.NewSender(logger), keys, pushPreferences(store, operatorConfig), logger)
			pushConfig.Enabled, pushConfig.PublicKey, pushConfig.Watcher = true, keys.PublicKeyString(), pushManager
			statuses.push = pushManager
		}
		pushHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewPushHandlers(pushConfig))
		mux.Handle("GET /api/v1/push/key", pushHandler)
		mux.Handle("PUT /api/v1/push/devices", pushHandler)
		mux.Handle("DELETE /api/v1/push/devices", pushHandler)

		var liveEvents api.LiveEvents
		if imapPool != nil {
			liveCfg, err := live.ConfigFromEnv()
			if err != nil {
				logger.Warn("invalid live-update settings; using the defaults", "error", err)
				liveCfg = live.Config{}
			}
			// A watch restarting after an error reads the account's current
			// credentials; one whose account is gone ends (specs/011 B13).
			// A notifier started for push resumes where the last one stood,
			// and reports where it stands as it goes.
			var resumeFor func(userID string) map[string]map[string]live.FolderPosition
			hubOpts := []live.HubOption{live.WithResolver(liveWatchResolver(store.GetMailAccount, keyring, dialFor))}
			if pushManager != nil {
				resumeFor = pushManager.ResumeFor
				hubOpts = append(hubOpts, live.WithNotifyProgress(pushManager.Progress))
			}
			hubOpts = append(hubOpts, live.WithNotifySource(notifySource(authService, store, keyring, dialFor, resumeFor)))
			hub = live.NewHub(liveCfg, imapPool, logger, hubOpts...)
			liveEvents = hub
			closer.hub = hub
			if pushManager != nil {
				pushManager.Start(context.Background(), hub)
			}
		}
		resolveLiveConfig := func(ctx context.Context, accountID string) (string, imap.SessionConfig, error) {
			user, account, cfg, err := resolveIMAPConfig(ctx, accountID, true)
			if err == nil && account.CredentialStatus == auth.CredentialStatusNeedsUpdate {
				return "", imap.SessionConfig{}, errStoredPasswordRefused
			}
			return user.ID, cfg, err
		}
		mux.Handle("GET /api/v1/accounts/{accountID}/events", requireAuth(api.NewEventsHandler(liveEvents, resolveLiveConfig)))

		// New mail across every account of the user: per user, so the
		// access token alone, like the preferences.
		var notificationEvents api.NotificationEvents
		if hub != nil {
			notificationEvents = hub
		}
		mux.Handle("GET /api/v1/notifications/events", api.RequireAccessToken(tokens, accessCheck)(api.NewNotificationsHandler(notificationEvents)))

		// specs/009-drafts-backend: one AccountLocks shared by the draft
		// endpoints and the send endpoint's draft removal, so a send and a
		// concurrent autosave of the same draft are ordered.
		draftLocks := api.NewAccountLocks()
		draftsHandler := requireAuth(api.NewDraftHandlers(resolveIMAPEngine, draftLocks))
		mux.Handle("POST /api/v1/accounts/{accountID}/drafts", draftsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)
		mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)

		// specs/021: address suggestions from recent Sent and INBOX mail.
		mux.Handle("GET /api/v1/accounts/{accountID}/correspondents", requireAuth(api.NewCorrespondentsHandlers(authService, resolveIMAPEngine, correspondentsCache)))

		// specs/022: conversation rows and one message's conversation, from a
		// per-folder index dropped with the account (accountChanged above).
		conversationsHandler := requireAuth(api.NewConversationHandlers(authService, resolveIMAPEngine, conversationIndexes))
		mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/conversations", conversationsHandler)
		mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation", conversationsHandler)

		resolveSMTPConfig := smtpConfigResolver(keyring, dialFor)
		sender := &smtp.Client{Logger: logger}
		mux.Handle("POST /api/v1/accounts/{accountID}/messages", requireAuth(api.NewSmtpHandlers(sender, resolveSMTPConfig, resolveIMAPEngine, draftLocks)))

		// --- Scheduled send ---
		//
		// Messages wait in the account's Scheduled folder and the scheduler
		// sends them with nobody signed in, on sessions from the pool. It
		// starts after the hub and stops before it.
		if imapPool != nil {
			var notifier schedule.Notifier
			if pushManager != nil {
				notifier = pushManager
			}
			scheduleStore := schedule.NewStore(dbPool)
			accounts := scheduleAccounts{getAccount: store.GetMailAccount, keyring: keyring, dialFor: dialFor, pool: imapPool}
			scheduler = schedule.New(scheduleStore, accounts, sender, notifier, logger)
			scheduler.Start(context.Background())
			scheduledHandler := requireAuth(api.NewScheduledHandlers(scheduleStore, scheduler, resolveSMTPConfig, resolveIMAPEngine, draftLocks))
			mux.Handle("POST /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
			mux.Handle("GET /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
			mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/send", scheduledHandler)
			mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel", scheduledHandler)
		} else {
			logger.Info("scheduled send off: it needs the IMAP connection pool")
		}

		resolveSieveConfig := sieveConfigResolver(keyring, dialFor, sieveSources{
			operator: operatorConfig,
			finder:   sieveFinder,
			user:     store.GetUserByID,
		})
		manager := &sieve.Client{Logger: logger}
		mux.Handle("/api/v1/accounts/{accountID}/sieve/", requireAuth(api.NewSieveHandlers(manager, resolveSieveConfig)))

		// specs/023: the auto-reply, a block Imapio owns in the active Sieve
		// script, behind the same checks as the script routes.
		autoReplyHandler := requireAuth(api.NewAutoReplyHandlers(manager, resolveSieveConfig, authService))
		mux.Handle("GET /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)

		// Filter rules, a block Imapio owns in its own script, behind the
		// same checks as the script routes; Trash comes from the IMAP roles.
		filtersHandler := requireAuth(api.NewFiltersHandlers(manager, resolveSieveConfig, resolveIMAPEngine))
		mux.Handle("GET /api/v1/accounts/{accountID}/filters", filtersHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/filters", filtersHandler)
		mux.Handle("POST /api/v1/accounts/{accountID}/filters/activate", filtersHandler)
	}

	addr := os.Getenv("IMAPIO_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	// The frontend, registered last as the catch-all so every API route above wins: the built files
	// when IMAPIO_WEB_DIR names them (the production image), or the Vite dev server when
	// IMAPIO_DEV_FRONTEND names it (the dev stack).
	// The manifest and app icons depend on the address, so they are the brand's and not files of
	// the frontend; mounted here, neither the built files nor the dev proxy ever answers them.
	webDir, devFrontend := os.Getenv("IMAPIO_WEB_DIR"), os.Getenv("IMAPIO_DEV_FRONTEND")
	brandHandler := brand.Handler(operatorConfig, webDir)
	mux.Handle("GET /brand.js", brandHandler)
	mux.Handle("GET /brand/logo/{hash}", brandHandler)
	mux.Handle("GET /brand/icon/{hash}", brandHandler)
	mux.Handle("GET /manifest.webmanifest", brandHandler)
	mux.Handle("GET /apple-touch-icon.png", brandHandler)
	switch {
	case webDir != "" && devFrontend != "":
		logger.Error("IMAPIO_WEB_DIR and IMAPIO_DEV_FRONTEND cannot both be set")
		os.Exit(1)
	case webDir != "":
		site, err := web.Handler(webDir)
		if err != nil {
			logger.Error("cannot serve the frontend (IMAPIO_WEB_DIR)", "error", err)
			os.Exit(1)
		}
		mux.Handle("/", site)
		logger.Info("serving the frontend", "dir", webDir)
	case devFrontend != "":
		site, err := web.DevProxy(devFrontend, logger)
		if err != nil {
			logger.Error("cannot proxy the frontend (IMAPIO_DEV_FRONTEND)", "error", err)
			os.Exit(1)
		}
		mux.Handle("/", site)
		logger.Info("proxying the frontend", "target", devFrontend)
	}

	srv := api.NewServer(addr, web.SecurityHeaders(api.WithClientAddress(operatorConfig.TrustedProxies(), mux)))

	if hub != nil {
		// Live-event streams never finish by themselves, so Shutdown would
		// wait for them until it times out: ending the watches ends them.
		// Push's streams end first, so their last positions are saved
		// before the hub stops reporting them.
		srv.RegisterOnShutdown(func() {
			if pushManager != nil {
				pushManager.Close()
			}
			hub.Close()
		})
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

	stopJobs()
	// The scheduler stops first: sends in flight get a moment to finish,
	// while the hub and the pool they use are still up.
	if scheduler != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		scheduler.Stop(stopCtx)
		stopCancel()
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
// constructs the auth.Service, sealing secrets with keyring and signing
// access tokens with a key from IMAPIO_MASTER_KEY. Missing/invalid configuration is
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

func setupAuth(logger *slog.Logger, keyring *secrets.Keyring, locateSieve auth.SieveLocator, opts ...auth.ServiceOption) (pool *pgxpool.Pool, service auth.Service, store auth.Store, tokens *auth.TokenSigner, sieveFinder *auth.SieveFinder, ok bool) {
	dbURL := os.Getenv("IMAPIO_DATABASE_URL")
	if dbURL == "" {
		logger.Warn("IMAPIO_DATABASE_URL not set; auth/account/IMAP/SMTP/Sieve routes will not be mounted")
		return nil, nil, nil, nil, nil, false
	}

	tokens, err := auth.NewTokenSignerFromEnv()
	if err != nil {
		// Never log the raw IMAPIO_MASTER_KEY value or err's underlying
		// detail beyond auth.NewTokenSignerFromEnv's own already-safe
		// message (it never includes the key itself).
		logger.Warn("could not derive the access-token key from IMAPIO_MASTER_KEY; auth/account/IMAP/SMTP/Sieve routes will not be mounted", "error", err)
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

// requestAccount returns the Mail Account RequireAccountOwnership resolved
// for this request, provided it is the one asked for.
// connectionCloser is the auth.ConnectionCloser for logout, account
// removal and credential updates: it ends the live watches first, so none
// reconnects with the old credentials, then closes the pool's sessions
// (specs/011 B13). Both run even if the first fails.
type connectionCloser struct {
	hub  auth.ConnectionCloser // nil until the hub exists
	pool auth.ConnectionCloser
	// statuses, when set, forgets an account's credential status whenever
	// its connections are closed: the auth service closes them after every
	// change it makes to the stored password or status.
	statuses *credentialStatuses
}

func (c *connectionCloser) CloseAccount(ctx context.Context, accountID string) error {
	err := c.close(func(cc auth.ConnectionCloser) error { return cc.CloseAccount(ctx, accountID) })
	if c.statuses != nil {
		c.statuses.forget(accountID)
	}
	return err
}

func (c *connectionCloser) CloseUser(ctx context.Context, userID string) error {
	return c.close(func(cc auth.ConnectionCloser) error { return cc.CloseUser(ctx, userID) })
}

func (c *connectionCloser) close(do func(auth.ConnectionCloser) error) error {
	var errs []error
	for _, cc := range []auth.ConnectionCloser{c.hub, c.pool} {
		if cc == nil {
			continue
		}
		if err := do(cc); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// imapSessionConfig builds account's IMAP session settings, dialling as
// dialFor decides for the host.
func imapSessionConfig(keyring *secrets.Keyring, dialFor auth.DialPolicy, account auth.MailAccount) (imap.SessionConfig, error) {
	secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil {
		return imap.SessionConfig{}, err
	}
	return imap.SessionConfig{
		AccountID: account.ID,
		Host:      account.IMAPHost,
		Port:      account.IMAPPort,
		TLSMode:   account.IMAPTLSMode,
		Username:  account.IMAPUsername,
		Secret:    string(secret),
		Dial:      dialFor(account.IMAPHost),
	}, nil
}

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

func requestAccount(ctx context.Context, accountID string) (auth.MailAccount, bool) {
	account, ok := api.AccountFromContext(ctx)
	if !ok || account.ID != accountID {
		return auth.MailAccount{}, false
	}
	return account, true
}

// errAccountNotResolved means a resolver ran without the ownership
// middleware in front of it: a wiring error, never a client error.
func errAccountNotResolved(accountID string) error {
	return fmt.Errorf("auth: account %q was not resolved by the ownership check", accountID)
}

// smtpConfigResolver builds the send endpoint's SMTP settings from the
// account the ownership middleware put in the request context. An account
// without them is config.ErrSMTPNotConfigured (409 smtp_not_configured).
func smtpConfigResolver(keyring *secrets.Keyring, dialFor auth.DialPolicy) api.SmtpConfigResolver {
	return func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return smtp.SMTPConfig{}, errAccountNotResolved(accountID)
		}
		return smtpConfigFor(keyring, dialFor, account)
	}
}

// smtpConfigFor is account's outgoing server settings with its secret
// decrypted; config.ErrSMTPNotConfigured when it has none.
func smtpConfigFor(keyring *secrets.Keyring, dialFor auth.DialPolicy, account auth.MailAccount) (smtp.SMTPConfig, error) {
	if account.SMTPHost == nil || account.SMTPUsername == nil || account.SMTPSecretEncrypted == nil {
		return smtp.SMTPConfig{}, fmt.Errorf("account %q: %w", account.ID, config.ErrSMTPNotConfigured)
	}
	secret, err := keyring.Open(account.SMTPSecretEncrypted, auth.SMTPSecretColumn.AD(account.ID))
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
		Dial:      dialFor(*account.SMTPHost),
	}, nil
}

// sieveSources is where sieveConfigResolver finds Sieve settings besides
// the account's stored ones. Every field may be nil.
type sieveSources struct {
	// operator's `servers` entry for the account's domain, when it names a
	// sieve server, overrides the stored settings, as for IMAP and SMTP.
	operator *config.Config
	// finder looks up and stores settings for an account that has none.
	finder *auth.SieveFinder
	// user reads the stored User: a primary account's address is the
	// User's sign-in address.
	user func(ctx context.Context, userID string) (auth.User, error)
}

// address is the account's address: the User's sign-in address for the
// primary account, else the IMAP username (which may not be an address).
func (src sieveSources) address(ctx context.Context, account auth.MailAccount) (string, error) {
	if account.IsPrimary && src.user != nil {
		if u, ok := api.UserFromContext(ctx); ok {
			stored, err := src.user(ctx, u.ID)
			if err != nil {
				return "", err
			}
			if stored.SignInAddress != nil {
				return *stored.SignInAddress, nil
			}
		}
	}
	return account.IMAPUsername, nil
}

// sieveConfigResolver builds the Sieve endpoints' settings for the account
// the ownership middleware put in the request context: a matching
// `servers` entry's sieve, else the stored settings, else settings found
// now (src.finder, at most once an hour per account). With none,
// config.ErrSieveNotConfigured (404 sieve_not_configured). The configured
// and found servers log in with the IMAP username and password.
func sieveConfigResolver(keyring *secrets.Keyring, dialFor auth.DialPolicy, src sieveSources) api.SieveConfigResolver {
	return func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return sieve.SieveConfig{}, errAccountNotResolved(accountID)
		}
		address := ""
		if src.operator != nil || (src.finder != nil && !auth.HasSieve(account)) {
			a, err := src.address(ctx, account)
			if err != nil {
				return sieve.SieveConfig{}, err
			}
			address = a
		}
		if src.operator != nil {
			_, domain, _ := strings.Cut(address, "@")
			if s, ok := src.operator.ServerFor(domain); ok && !s.IsDefault && s.Sieve != nil {
				secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
				if err != nil {
					return sieve.SieveConfig{}, err
				}
				return sieve.SieveConfig{
					AccountID: account.ID,
					Host:      s.Sieve.Host,
					Port:      s.Sieve.Port,
					TLSMode:   imap.TLSMode(s.Sieve.TLS),
					Username:  account.IMAPUsername,
					Secret:    string(secret),
					Dial:      dialFor(s.Sieve.Host),
				}, nil
			}
		}
		if !auth.HasSieve(account) {
			found, ok := src.finder.Fill(ctx, account, address)
			if !ok {
				return sieve.SieveConfig{}, config.ErrSieveNotConfigured
			}
			account = found
		}
		username, encrypted, ad := auth.SieveLogin(account)
		secret, err := keyring.Open(encrypted, ad)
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
			Username:  username,
			Secret:    string(secret),
			Dial:      dialFor(*account.SieveHost),
		}, nil
	}
}

// errStoredPasswordRefused answers a request for an account whose stored
// password the mail server refused: it isn't tried again until a new one is
// stored, since a server that bans an address after repeated failures would
// otherwise ban Imapio's own.
var errStoredPasswordRefused = &imap.ErrReauthRequired{Err: errors.New("the mail server refused the stored password; waiting for a new one")}

// credentialStatuses keeps each Mail Account's credential status in step
// with the logins made with its stored password: a login the server refuses
// (imap.ErrReauthRequired, not a network or server failure) marks the
// stored password stale, and a later successful one clears that. While it
// is stale, start refuses further logins without connecting.
//
// It remembers each account's status, so the database is read once per
// account and written only when the status changes. The auth service closes
// an account's connections (connectionCloser) after every password or
// status it writes, which makes forget drop the memory. Failing to write
// the status is logged and never masks the login's own result.
type credentialStatuses struct {
	logger *slog.Logger
	// store and keyring are set before the server starts; nil store
	// means no database, and nothing is recorded or refused.
	store   auth.Store
	keyring *secrets.Keyring
	// push, when set before the server starts, hears of a stored password
	// the server refused and of one that works again, so a person's devices
	// are told to sign in again once.
	push pushNotifier

	mu    sync.Mutex
	known map[string]*accountStatus
}

// accountStatus is one account's remembered status. Its lock is held across
// the store calls, so a refused and a successful login racing on one
// account can't leave the memory saying something else than the store.
type accountStatus struct {
	mu     sync.Mutex
	status string // "" until read or written
	// generation counts the password changes seen (forget): a login that
	// started under an earlier one used a password no longer stored.
	generation uint64
	// worked is true once a login with the current password succeeded. The
	// first success after a start or a password change tells push the
	// account works: the auth service writes "ok" itself when a new password
	// is stored, so the status alone never shows the change back.
	worked bool
}

func newCredentialStatuses(logger *slog.Logger) *credentialStatuses {
	return &credentialStatuses{logger: logger, known: make(map[string]*accountStatus)}
}

func (c *credentialStatuses) entry(accountID string) *accountStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.known[accountID]
	if e == nil {
		e = &accountStatus{}
		c.known[accountID] = e
	}
	return e
}

// seed sets accountID's remembered status to one just read from the store.
func (c *credentialStatuses) seed(accountID, status string) {
	e := c.entry(accountID)
	e.mu.Lock()
	e.status = status
	e.mu.Unlock()
}

// start is called before a login with cfg, the account's stored
// credentials. It refuses with errStoredPasswordRefused while the account is
// needs_update; otherwise done records the login's result.
func (c *credentialStatuses) start(userID string, cfg imap.SessionConfig) (done func(error), err error) {
	noop := func(error) {}
	if c.store == nil {
		return noop, nil
	}
	e := c.entry(cfg.AccountID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		account, err := c.store.GetMailAccount(ctx, userID, cfg.AccountID)
		cancel()
		if err != nil {
			// Unknown: the login goes ahead and its result decides.
			c.logger.Warn("failed to read mail account credential status before a login", "accountId", cfg.AccountID, "error", err)
		} else {
			e.status = account.CredentialStatus
		}
	}
	if e.status == auth.CredentialStatusNeedsUpdate {
		return nil, errStoredPasswordRefused
	}
	generation := e.generation
	return func(err error) { c.record(userID, cfg, generation, err) }, nil
}

// record notes the result of a login with cfg that started at generation.
func (c *credentialStatuses) record(userID string, cfg imap.SessionConfig, generation uint64, loginErr error) {
	var want string
	var reauth *imap.ErrReauthRequired
	switch {
	case errors.As(loginErr, &reauth):
		want = auth.CredentialStatusNeedsUpdate
	case loginErr == nil:
		want = auth.CredentialStatusOK
	default:
		// The server couldn't be reached or failed: nothing is known
		// about the password.
		return
	}

	accountID := cfg.AccountID
	e := c.entry(accountID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.generation != generation {
		// The password changed while this login ran: its result is about
		// the old one.
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e.status == "" || want == auth.CredentialStatusNeedsUpdate {
		account, err := c.store.GetMailAccount(ctx, userID, accountID)
		if err != nil {
			c.logger.Warn("failed to read mail account credential status after a login", "accountId", accountID, "error", err)
			return
		}
		e.status = account.CredentialStatus
		// A login can start from settings read before a new password was
		// stored (another instance, or a request already under way): only
		// a refusal of the password stored now marks the account.
		if want == auth.CredentialStatusNeedsUpdate && !c.isStored(account, cfg.Secret) {
			return
		}
	}
	if e.status != want {
		if err := c.store.SetMailAccountCredentialStatus(ctx, userID, accountID, want); err != nil {
			c.logger.Warn("failed to update mail account credential status after a login", "accountId", accountID, "status", want, "error", err)
			return
		}
		c.logger.Info("mail account credential status changed", "accountId", accountID, "status", want)
		if want == auth.CredentialStatusNeedsUpdate && c.push != nil {
			c.push.Reauth(userID, accountID, c.address(ctx, userID, cfg))
		}
	}
	e.status = want
	switch {
	case want == auth.CredentialStatusNeedsUpdate:
		e.worked = false
	case !e.worked:
		e.worked = true
		if c.push != nil {
			c.push.Restored(accountID)
		}
	}
}

// address is the account's address for the sign-in-again push: the User's
// sign-in address for the primary account, else the IMAP username. A failed
// read is logged and falls back to the username.
func (c *credentialStatuses) address(ctx context.Context, userID string, cfg imap.SessionConfig) string {
	account, err := c.store.GetMailAccount(ctx, userID, cfg.AccountID)
	if err != nil {
		c.logger.Warn("failed to read a mail account for the sign-in-again push", "accountId", cfg.AccountID, "error", err)
		return cfg.Username
	}
	if account.IsPrimary {
		user, err := c.store.GetUserByID(ctx, userID)
		if err != nil {
			c.logger.Warn("failed to read a user for the sign-in-again push", "accountId", cfg.AccountID, "error", err)
		} else if user.SignInAddress != nil {
			return *user.SignInAddress
		}
	}
	return account.IMAPUsername
}

// isStored reports whether secret is account's stored IMAP password.
func (c *credentialStatuses) isStored(account auth.MailAccount, secret string) bool {
	if c.keyring == nil {
		return true
	}
	stored, err := c.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil {
		c.logger.Warn("failed to read the stored IMAP password after a refused login", "accountId", account.ID, "error", err)
		return false
	}
	return subtle.ConstantTimeCompare(stored, []byte(secret)) == 1
}

// forget drops what is remembered for accountID after its stored password
// or status changed elsewhere, and makes logins already under way with the
// old password record nothing.
func (c *credentialStatuses) forget(accountID string) {
	e := c.entry(accountID)
	e.mu.Lock()
	e.status = ""
	e.generation++
	e.worked = false
	e.mu.Unlock()
}
