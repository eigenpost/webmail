package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/brand"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/devicesetup"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/live"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mcp"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/schedule"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/setup"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
	"github.com/eigenpost/webmail/backend/internal/web"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	// `eigenpost config ...` edits the operator configuration and exits;
	// anything else starts the server.
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(config.RunCommand(os.Args[2:], os.Stdout, os.Stderr, os.Getenv("EIGENPOST_CONFIG")))
	}
	// `server keys ...` manages the keyset for stored secrets, and exits.
	if len(os.Args) > 1 && os.Args[1] == "keys" {
		os.Exit(runKeysCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `server migrate` brings the database schema up to this version, and exits.
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		os.Exit(runMigrateCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `eigenpost invite ...` runs on the server, for the operator, and exits.
	if len(os.Args) > 1 && isInviteCommand(os.Args[1]) {
		os.Exit(runInviteCommand(os.Args[1:], os.Stdout, os.Stderr))
	}
	// `eigenpost import ...` copies another server's mailboxes into the bundled
	// one, for a maintenance window, and exits.
	if len(os.Args) > 1 && os.Args[1] == "import" {
		os.Exit(runImportCommand(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// The keyset seals every stored secret. Without it nothing stored can be
	// read or written, so the server doesn't start. A new install makes its
	// own on the first start.
	keysetPath, err := ensureKeyset(logger)
	if err != nil {
		logger.Error("could not make the keyset (EIGENPOST_KEYSET_FILE, EIGENPOST_DATA_DIR)", "error", err)
		os.Exit(1)
	}
	keyring, err := secrets.LoadFile(keysetPath)
	if err != nil {
		logger.Error("could not load the keyset (EIGENPOST_KEYSET_FILE)", "error", err)
		os.Exit(1)
	}

	// --- Operator configuration ---
	//
	// Read once, before anything else: an invalid file stops start-up.
	// operatorConfig is immutable; the resolver, the dial policy and the
	// access checks take it.
	operatorConfig, err := loadOperatorConfig(logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		logger.Error("invalid operator configuration (EIGENPOST_CONFIG)", "error", err)
		os.Exit(1)
	}
	logger.Info("operator configuration loaded", "path", os.Getenv("EIGENPOST_CONFIG"), "signInRestricted", operatorConfig.SignInRestricted())
	humanCheckVerifier, err := humanCheck(operatorConfig, os.Getenv)
	if err != nil {
		logger.Error("invalid human check", "error", err)
		os.Exit(1)
	}
	var pagePolicy []web.Option
	if humanCheckVerifier != nil {
		logger.Info("human check on for sign-in and the forgotten-password form", "siteKey", humanCheckVerifier.SiteKey())
		pagePolicy = append(pagePolicy, web.WithHumanCheck())
	}

	// One resolver (configuration, then discovery, cached per domain) for
	// every sign-in, and one dial policy for every mail-server connection:
	// hosts the configuration doesn't name go through the guarded dialer.
	// The bundled mail server's domains are routed to it ahead of `default` and
	// discovery, from a list read now and every few minutes after.
	bundled, err := newBundled(operatorConfig)
	if err != nil {
		logger.Error("could not set up the bundled mail server", "error", err)
		os.Exit(1)
	}
	resolver := discovery.New(operatorConfig, append([]discovery.Option{discovery.WithLogger(logger)}, bundled.resolverOptions()...)...)
	bundled.firstRefresh(resolver, logger)
	dialFor := dialPolicy(operatorConfig, discovery.NewSafeDialer(nil).DialContext)
	// The sign-in lists with the bundled server's domains allowed, for the
	// domains invitations are offered in.
	lists := newAccessLists(operatorConfig, resolver)
	// Who may sign in and be added: one set of rules, the admin app's or
	// those read from the lists and the outside services' rules.
	rules := accessRules(operatorConfig, resolver, provider.NewMXCache(net.DefaultResolver))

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
	// from the connection pool unless EIGENPOST_IMAP_POOL=off.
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
	// EIGENPOST_IMAP_POOL=off keeps the connection-per-request path.
	poolCfg, err := pool.ConfigFromEnv()
	if err != nil {
		logger.Warn("invalid IMAP pool settings; using the defaults", "error", err)
		poolCfg = pool.DefaultConfig()
	}
	var imapPool *pool.Pool
	// sievePool keeps each account's ManageSieve connection between calls; set with the Sieve
	// routes, closed at shutdown.
	var sievePool *sieve.Pool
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
	go resolver.KeepBundledFresh(jobs)
	// Delivery history shows only what the bundled server keeps, which is
	// nothing for a mailbox until this sets it.
	go bundled.keepHistory(jobs, logger)
	authOpts := []auth.ServiceOption{
		auth.WithServerResolver(resolver), auth.WithDialPolicy(dialFor), auth.WithAccess(rules),
		// Failed sign-ins and wrong two-factor codes are slowed per address
		// and per client IP; a limit with attempts 0 is off
		// and was warned about when the configuration loaded.
		auth.WithLimits(operatorConfig.Limits()),
		auth.WithBackground(jobs),
	}
	// The brands given to hosts, domains and people, kept in the database
	// and read again on each change; none until the database is up.
	brands := brand.NewStore(operatorConfig)
	// The admin app's settings over the file's: the file's alone until the
	// database is up, then put in force through operatorConfig, which every
	// part of the server reads.
	operatorSettings := settings.NewStore(operatorConfig, keyring)
	domainSenders := bundled.domainSender()
	authOpts = append(authOpts, accountAccessOptions(operatorConfig, dialFor, logger, brands.BrandForPerson, operatorSettings, domainSenders)...)
	authOpts = append(authOpts, bundled.authOptions(resolver)...)
	// With the bundled server's identity service, its mailboxes sign in with
	// tokens and keep no password; idStore gets the database below.
	idTokens, idStore, err := bundled.identityTokens(logger, keyring)
	if err != nil {
		logger.Error("could not set up the bundled mail server's identity service", "error", err)
		os.Exit(1)
	}
	if idTokens != nil {
		authOpts = append(authOpts, auth.WithIdentity(idTokens), auth.WithSecondFactorRequired(bundled.secondFactorRequired()))
	}
	// The bootstrap address becomes an administrator as it signs in, so a
	// fresh install needs no restart; it is also promoted at start below.
	if address, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
		authOpts = append(authOpts, auth.WithBootstrapAdmin(address))
	}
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
	if idTokens != nil {
		statuses.setup = idTokens.SetupRequired
	}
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
		logger.Info("imap connection pool off: one connection per request (EIGENPOST_IMAP_POOL=off)")
	}

	// sieveFinder fills in missing Sieve settings at sign-in, add-account
	// and an account's first Sieve request.
	dbPool, authService, store, tokens, sieveFinder, ok := setupAuth(logger, keyring, resolver, authOpts...)
	healthDB = dbPool
	if ok {
		domainSenders.useChecks(&mailadmin.PostgresChecks{Pool: dbPool})
	}
	// setupState is the browser setup of a new install; nil without a database.
	var setupState *setup.Service
	if ok {
		if err := operatorSettings.Open(context.Background(), &settings.PostgresRows{Pool: dbPool}); err != nil {
			logger.Error("could not read the admin app's settings; the operator file's are used", "error", err)
		}
		var setupOpts []setup.Option
		if _, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
			setupOpts = append(setupOpts, setup.WithBootstrapAdmin())
		}
		setupCtx, setupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		setupState, err = setup.Start(setupCtx, &setup.PostgresStore{Pool: dbPool}, dataDir(keysetPath), logger, setupOpts...)
		setupCancel()
		if err != nil {
			logger.Error("could not read the setup's state", "error", err)
			os.Exit(1)
		}

		// dbPool is closed explicitly at the end of main, after the HTTP
		// server and the IMAP pool: a defer would be skipped by os.Exit.
		statuses.store, statuses.keyring = store, keyring
		if idStore != nil {
			idStore.store = store
		}
		// Brands live in the admin app; the operator file's are copied in once.
		if err := brands.Open(context.Background(), &brand.PostgresRows{Pool: dbPool}); err != nil {
			logger.Error("could not read the brands; none is shown until a restart reads them", "error", err)
		} else if err := brands.CopyFileBrands(context.Background(), logger); err != nil {
			logger.Error("could not copy the operator file's brands into the admin app", "error", err)
		}

		// Accounts at Google and Microsoft sign in with access tokens renewed
		// from their stored grant. The set is the operator file's
		// registrations with the dashboard's over them, swapped when an
		// administrator changes one.
		providers, err := buildProviders(operatorConfig)
		if err != nil {
			logger.Error("could not set up sign-in through the providers (providers in EIGENPOST_CONFIG)", "error", err)
			os.Exit(1)
		}
		providerSet := provider.NewSet(providers)
		providerSettings := provider.NewStore(operatorConfig, keyring, providerSet)
		if err := providerSettings.Open(context.Background(), &provider.PostgresSettings{Pool: dbPool}); err != nil {
			logger.Error("could not read the dashboard's sign-in providers; the operator file's are used", "error", err)
		}
		grants := providerTokens(logger, providerSet, store, keyring)
		closer.grants = grants
		closer.identity = idTokens
		creds := mailCredentials{keyring: keyring, tokens: grants, identity: idTokens, bundledIMAPHost: bundled.imapHost()}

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
		mux.Handle("/api/v1/auth/", api.NewAuthHandlers(authService, secureCookies(), api.WithTrustedProxies(operatorConfig.TrustedProxies()), api.WithBrands(brands.BrandForPerson),
			// Sign-in on the admin app's host admits administrators only.
			api.WithAdminHost(operatorConfig.IsAdminHost), api.WithHumanCheck(humanCheckVerifier)))

		// Every access-token request is checked against the rules in force;
		// a refused User's sessions end. Session lookups get the same check
		// inside the auth service.
		accessCheck := api.AccessCheck{Access: rules, Service: authService, SecureCookies: secureCookies()}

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
		// A primary mailbox on the bundled server keeps its second factors
		// there; these routes are the only ones open while one must be set up.
		factors := api.Factors{Auth: authService, Required: bundled.secondFactorRequired(), SecureCookies: secureCookies()}
		if idTokens != nil {
			factors.Service = idTokens
		}
		factorHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewFactorHandlers(factors))
		for _, route := range api.FactorRoutes {
			mux.Handle(route, factorHandler)
		}

		// Changing a password is the caller's own, like two-factor above.
		accountAccessHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewAccountAccessHandlers(authService, operatorConfig.TrustedProxies()...))
		mux.Handle("GET /api/v1/auth/password", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/password", accountAccessHandler)
		mux.Handle("GET /api/v1/auth/verify", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/verify", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/verify/email", accountAccessHandler)
		mux.Handle("POST /api/v1/auth/verify/passkey", accountAccessHandler)
		mux.Handle("GET /api/v1/auth/recovery-address", accountAccessHandler)
		mux.Handle("PUT /api/v1/auth/recovery-address", accountAccessHandler)
		// The person's own sign-ins, and signing out everywhere else.
		signInsHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewSignInsHandlers(authService))
		for _, pattern := range api.SignInsRoutes {
			mux.Handle(pattern, signInsHandler)
		}
		// Signed out: forgetting a password, and the links Eigenpost mails.
		// Signing in through Google and Microsoft: the routes are there only
		// when the operator configured a provider.
		providerHandlers := mountProviderRoutes(mux, logger, providerSet, operatorConfig, rules, authService, keyring, grants, secureCookies())

		accountRecoveryHandler := api.NewAccountRecoveryHandlers(authService, secureCookies(), providerSet.Names, rules, operatorConfig.IsAdminHost, humanCheckVerifier, operatorConfig.TrustedProxies()...)
		mux.Handle("GET /api/v1/auth/options", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/password/forgot", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/password/reset", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/recovery-address/confirm", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/invitations/accept", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/set-password", accountRecoveryHandler)
		mux.Handle("POST /api/v1/auth/set-password/check", accountRecoveryHandler)

		// --- Account management wiring ---
		//
		// GET/POST /api/v1/accounts and DELETE /api/v1/accounts/{accountID}
		// need only RequireAccessToken, not the RequireAccountOwnership check
		// below: auth.Service.ListAccounts/AddAccount/RemoveAccount are
		// already scoped/owner-checked internally
		// (RemoveAccount's own store.GetMailAccount(ctx, userID, accountID)
		// call is the ownership check for DELETE). Registered as precise,
		// non-subtree patterns (matching the existing
		// coexistence pattern for "POST .../messages" and ".../sieve/"
		// alongside the broader "/api/v1/accounts/" IMAP subtree below):
		// "GET|POST /api/v1/accounts" (no trailing slash) only matches that
		// exact literal path, and "DELETE /api/v1/accounts/{accountID}" is
		// a distinct method+pattern from every GET pattern the IMAP subtree
		// registers one level deeper, so none of these collide.
		// PUT .../credentials needs no
		// RequireAccountOwnership wrapping either -- Service.
		// UpdateCredentials is itself scoped to (userID, accountID),
		// exactly like AddAccount/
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
		// caller's administrator role (ErrNotAdministrator) rather than trusting anything derived here,
		// so no separate "require administrator" middleware exists --
		// admin_handlers.go's own error mapping is the only enforcement
		// point needed at this layer.
		// What administrators change in the admin app, kept 90 days; the
		// people's sign-ins, kept 30.
		activity := auth.NewAdminActivityLog(dbPool)
		// DKIM keys that stopped signing go a week later, with the daily prune.
		dkimKeys := &mailadmin.PostgresDKIM{Pool: dbPool}
		var dkimRetirement dkimRemover
		if server := bundled.server(); server != nil {
			dkimRetirement = api.DKIMRetirement{Server: server, Store: dkimKeys}
		}
		go pruneDaily(jobs, activity, store, dkimRetirement, logger)
		adminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewAdminHandlers(authService, activity))
		mux.Handle("POST /api/v1/admin/users/{userID}/2fa/disable", adminHandler)
		mux.Handle("GET /api/v1/admin/recovery-actions", adminHandler)
		// The dashboard's domains, mailboxes and aliases on the bundled mail
		// server. The handlers check the administrator role on every call; an
		// access token exists only once two-factor is done.
		// DNS checks run in the background and stop with the server; the
		// last of each domain is kept, so a restart shows it at once.
		mailAdminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewMailAdminHandlers(api.MailAdmin{
			Auth: authService, Server: bundled.server(), Refresh: resolver.Refresh, Activity: activity, Background: jobs,
			RoutedElsewhere: routedElsewhere(operatorConfig), Checks: &mailadmin.PostgresChecks{Pool: dbPool}, SignInAt: operatorConfig.SignInAt,
			DKIMKeys: dkimKeys, SenderProblem: domainSenders.problem,
		}))
		for _, pattern := range api.MailAdminRoutes() {
			mux.Handle(pattern, mailAdminHandler)
		}
		// Moving another server's mailboxes into the bundled one, in the
		// background until the server stops.
		importHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewImportAdminHandlers(api.ImportAdmin{
			Auth: authService, Runner: optionalRunner(importRunner(jobs, newImporter(bundled, dbPool, keyring, logger))), Activity: activity,
		}))
		for _, pattern := range api.ImportAdminRoutes {
			mux.Handle(pattern, importHandler)
		}
		// The server's public addresses, for the records the admin hosts
		// need; found at first ask and kept a while.
		publicAddresses := publicaddr.New(bundled.listening(), logger)
		// Administrators, the activity log and the admin app's own settings,
		// which need no mail server.
		peopleAdminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewPeopleAdminHandlers(api.PeopleAdmin{
			Auth: authService, Activity: activity, Webmail: operatorConfig.Webmail, Server: bundled.server(),
			PublicAddresses: publicAddresses.Get,
		}))
		for _, pattern := range api.PeopleAdminRoutes {
			mux.Handle(pattern, peopleAdminHandler)
		}
		// Brands and sign-in providers in the dashboard, for administrators.
		brandAdminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewBrandAdminHandlers(api.BrandAdmin{
			Auth: authService, Brands: brands, Activity: activity,
		}))
		for _, pattern := range api.BrandAdminRoutes {
			mux.Handle(pattern, brandAdminHandler)
		}
		providerAdminHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewProviderAdminHandlers(api.ProviderAdmin{
			Auth: authService, Providers: providerSettings, Webmails: operatorConfig.WebmailAddresses, Activity: activity,
		}))
		for _, pattern := range api.ProviderAdminRoutes {
			mux.Handle(pattern, providerAdminHandler)
		}
		// Setup, the settings the operator file holds, and the keys.
		keys := &keyManager{path: keysetPath, keyring: keyring, pool: dbPool, logger: logger, jobs: jobs}
		recordCtx, recordCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := keys.record(recordCtx); err != nil {
			logger.Warn("could not note the keys' dates", "error", err)
		}
		recordCancel()
		mountSetup(mux, setupDeps{
			cfg: operatorConfig, state: setupState, service: authService, settings: operatorSettings, bundled: bundled,
			resolver: resolver, access: rules, activity: activity, keys: keys, logger: logger, publicAddresses: publicAddresses,
			dialFor: dialFor, brandFor: brands.BrandForPerson,
			requireUser: func(h http.Handler) http.Handler { return api.RequireAccessToken(tokens, accessCheck)(h) },
		})
		invitationsHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewInvitationHandlers(authService, invitationDomains(operatorConfig, resolver, lists), activity))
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
		// IsAdministrator is deliberately not self-service: an operator-set
		// env var promotes one already-existing User to administrator on
		// startup. Best-effort and non-fatal, matching this function's
		// existing degrade-gracefully convention -- a failure here must
		// never prevent the server from starting.
		if bootstrapAdmin := os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL"); bootstrapAdmin != "" {
			if address, err := config.NormalizeAddress(bootstrapAdmin); err != nil {
				logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL is not an email address")
			} else {
				bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 10*time.Second)
				promoted, err := store.PromoteAdministratorByAddress(bootstrapCtx, address)
				bootstrapCancel()
				if err != nil {
					logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: failed to promote administrator", "error", err)
				} else if !promoted {
					logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: nobody has signed in with that address yet; it becomes an administrator when it does")
				} else {
					logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: promoted matching User to administrator")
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
			cfg, err := imapSessionConfig(creds, dialFor, account)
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
		// Calendars, live over CalDAV on each account's own server. Message
		// structures use them too, to place the invitations mail carries.
		calendars := newCalendarService(operatorConfig, discovery.NewSafeDialer(nil).DialContext, calendar.WithLogger(logger))
		calSources := calendarSources{
			operator:      operatorConfig,
			servesBundled: resolver.ServesBundled,
			user:          store.GetUserByID,
			token:         grants.Source,
		}
		openCalendars := calendarOpener(calendars, creds, calSources)
		// Deferred previews fetch over several pooled sessions at once.
		imapOpts := []api.ImapHandlersOption{api.WithInvitations(openCalendars)}
		if imapPool != nil {
			imapOpts = append(imapOpts, api.WithPreviewParallelism(api.PoolPreviewParallelism(imapPool)))
		}
		if store != nil {
			imapOpts = append(imapOpts, api.WithAuthservID(authservFor(operatorConfig, store)))
		}
		// Drafts an assistant wrote carry its name in lists and when opened.
		var listOpts []api.ImapHandlersOption
		if assistantStore, ok := store.(auth.AssistantStore); ok {
			listOpts = append(listOpts, api.WithDraftAuthors(auth.NewAssistants(assistantStore)))
		}
		// One Muter for the lists and the live hub: replies to muted
		// conversations are muted as they arrive, or at the next list.
		muter := live.NewMuter()
		listOpts = append(listOpts, api.WithMuter(muter))
		imapOpts = append(imapOpts, listOpts...)
		// Bundled accounts' Rejects and report folders, named in the folder list and kept
		// quiet by the live hub; their junk settings.
		bundledMailboxes := bundled.mailboxes()
		imapOpts = append(imapOpts, api.WithBundledMailboxes(bundledMailboxes))
		// The mail endpoints' moves are told to the live hub (set up below, when
		// live updates are on), so mail the person puts back in a folder isn't
		// announced as new.
		resolveMailEngine := func(ctx context.Context, accountID string) (imap.Engine, error) {
			engine, err := resolveIMAPEngine(ctx, accountID)
			if err != nil {
				return nil, err
			}
			return live.RecordMoves(engine, hub, accountID), nil
		}
		mux.Handle("/api/v1/accounts/", requireAuth(api.NewImapHandlers(resolveMailEngine, imapOpts...)))

		// --- Live updates ---
		//
		// One hub watches the folders open in browsers, on watch sessions
		// from the pool; with the pool off the endpoint answers 404
		// unsupported_extension.
		//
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
			pushManager = push.NewManager(pushStore, push.NewSender(logger), keys, pushPreferences(store, brands.BrandForPerson), logger)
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
			// credentials; one whose account is gone ends.
			// A notifier started for push resumes where the last one stood,
			// and reports where it stands as it goes.
			var resumeFor func(userID string) map[string]map[string]live.FolderPosition
			hubOpts := []live.HubOption{live.WithResolver(liveWatchResolver(store.GetMailAccount, creds, dialFor)), live.WithMuter(muter)}
			if pushManager != nil {
				resumeFor = pushManager.ResumeFor
				hubOpts = append(hubOpts, live.WithNotifyProgress(pushManager.Progress))
			}
			hubOpts = append(hubOpts, quietBundledFolders(bundledMailboxes, store.GetMailAccount)...)
			hubOpts = append(hubOpts, live.WithNotifySource(notifySource(authService, store, creds, dialFor, resumeFor)))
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

		// Junk settings, on the bundled server only.
		junkHandler := requireAuth(api.NewJunkHandlers(bundledMailboxes))
		mux.Handle("GET /api/v1/accounts/{accountID}/junk", junkHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/junk", junkHandler)

		// New mail across every account of the user: per user, so the
		// access token alone, like the preferences.
		var notificationEvents api.NotificationEvents
		if hub != nil {
			notificationEvents = hub
		}
		mux.Handle("GET /api/v1/notifications/events", api.RequireAccessToken(tokens, accessCheck)(api.NewNotificationsHandler(notificationEvents)))

		// One AccountLocks shared by the draft
		// endpoints and the send endpoint's draft removal, so a send and a
		// concurrent autosave of the same draft are ordered.
		draftLocks := api.NewAccountLocks()
		draftsHandler := requireAuth(api.NewDraftHandlers(resolveIMAPEngine, draftLocks))
		mux.Handle("POST /api/v1/accounts/{accountID}/drafts", draftsHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)
		mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)

		// Address suggestions from recent Sent and INBOX mail.
		mux.Handle("GET /api/v1/accounts/{accountID}/correspondents", requireAuth(api.NewCorrespondentsHandlers(authService, resolveIMAPEngine, correspondentsCache)))

		// Conversation rows and one message's conversation, from a
		// per-folder index dropped with the account (accountChanged above).
		conversationsHandler := requireAuth(api.NewConversationHandlers(authService, resolveIMAPEngine, conversationIndexes, listOpts...))
		mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/conversations", conversationsHandler)
		mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation", conversationsHandler)

		resolveSMTPConfig := smtpConfigResolver(creds, dialFor)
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
			accounts := scheduleAccounts{getAccount: store.GetMailAccount, creds: creds, dialFor: dialFor, pool: imapPool}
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

		resolveSieveConfig := sieveConfigResolver(creds, dialFor, sieveSources{
			operator:        operatorConfig,
			finder:          sieveFinder,
			user:            store.GetUserByID,
			bundledIMAPHost: bundled.imapHost(),
			bundledSieve:    bundled.sieve(),
		})
		sievePool = &sieve.Pool{Logger: logger}
		closer.sieve = sievePool
		manager := sievePool
		mux.Handle("/api/v1/accounts/{accountID}/sieve/", requireAuth(api.NewSieveHandlers(manager, resolveSieveConfig)))

		// The auto-reply, a block Eigenpost owns in the active Sieve
		// script, behind the same checks as the script routes.
		autoReplyHandler := requireAuth(api.NewAutoReplyHandlers(manager, resolveSieveConfig, authService))
		mux.Handle("GET /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)

		// Filter rules, a block Eigenpost owns in its own script, behind the
		// same checks as the script routes; Trash comes from the IMAP roles.
		filtersHandler := requireAuth(api.NewFiltersHandlers(manager, resolveSieveConfig, resolveIMAPEngine))
		mux.Handle("GET /api/v1/accounts/{accountID}/filters", filtersHandler)
		mux.Handle("PUT /api/v1/accounts/{accountID}/filters", filtersHandler)
		mux.Handle("POST /api/v1/accounts/{accountID}/filters/activate", filtersHandler)

		// Calendars and invitations behind the same checks. Calendar mail
		// goes through the account's normal send, so Sent keeps a copy.
		calendarHandler := requireAuth(api.NewCalendarHandlers(openCalendars, api.CalendarMail{
			Sender: sender,
			SMTP:   resolveSMTPConfig,
			IMAP:   resolveIMAPEngine,
		}))
		for _, route := range api.CalendarRoutes {
			mux.Handle(route, calendarHandler)
		}
		// A Google account's person allows calendar access through Google again.
		mux.Handle("POST /api/v1/accounts/{accountID}/calendar/access", requireAuth(http.HandlerFunc(providerHandlers.CalendarAccess)))
		// A phone's calendar is set up from a link the phone opens without signing in, so the
		// link carries its own sealed proof. It is a page of the webmail, outside /api; as a
		// route of its own it wins over the pages' catch-all below.
		phoneSetup := api.CalendarPhoneSetup{
			Sealer: keyring,
			Open:   openCalendars,
			Lookup: checkOwnership,
			Origin: phoneLinkOrigin(operatorConfig, secureCookies()),
		}
		mux.Handle(api.PhoneLinkRoute, requireAuth(api.NewPhoneLinkHandler(phoneSetup)))
		mux.Handle(api.CalendarSetupRoute, api.NewCalendarSetupHandler(phoneSetup))
		// App passwords for the person's phones and mail apps, made at the
		// bundled server's identity service with the mailbox's own token.
		appPasswords := api.AppPasswords{Grants: authService, CalDAV: calSources.deviceCalDAV}
		if idTokens != nil {
			appPasswords.Service = idTokens
		}
		appPasswordHandler := requireAuth(api.NewAppPasswordHandlers(appPasswords))
		for _, route := range api.AppPasswordRoutes {
			mux.Handle(route, appPasswordHandler)
		}
		// An iPhone, iPad or Mac gets its app password inside a profile, from a link it
		// opens without signing in, as the calendar's phone setup does. Links close within
		// minutes, and their app password goes with them when it was never used.
		deviceLinks := devicesetup.NewStore(dbPool)
		deviceSetup := api.DeviceSetup{
			Grants: authService,
			Links:  deviceLinks,
			Sealer: keyring,
			Origin: phoneLinkOrigin(operatorConfig, secureCookies()),
		}
		deviceCloser := devicesetup.Closer{Links: deviceLinks, Logger: logger}
		if idTokens != nil {
			deviceSetup.Service = idTokens
			deviceCloser.AppPasswords = idTokens
		}
		mux.Handle(api.AppleLinkRoute, requireAuth(api.NewAppleLinkHandler(deviceSetup)))
		mux.Handle(api.DeviceSetupRoute, api.NewDeviceSetupHandler(deviceSetup))
		go deviceCloser.Run(jobs)
		// Calendar accounts linked without mail, each looked up for the signed-in user only.
		calendarStore := calendar.NewStore(dbPool, keyring, auth.CalendarLinkPasswordColumn)
		calendarLinkHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewCalendarLinkHandlers(api.CalendarLinks{
			Store:   calendarStore,
			Service: calendars,
			// Plain HTTP only to a calendar server the configuration names, such as a test server.
			AllowHTTP: func(host string) bool { return operatorConfig.TrustedHost(host) || operatorConfig.CalendarHost(host) },
		}))
		for _, route := range api.CalendarLinkRoutes {
			mux.Handle(route, calendarLinkHandler)
		}
		// Calendar links subscribed to, fetched only through the guarded dialer: a link is
		// typed in by anyone, so it may never reach the private network, even after a redirect.
		calendarSubscriptionHandler := api.RequireAccessToken(tokens, accessCheck)(api.NewCalendarSubscriptionHandlers(api.CalendarSubscriptions{
			Store: calendarStore,
			Feeds: calendar.NewFeeds(discovery.NewSafeDialer(nil).DialContext, calendar.WithFeedLogger(logger)),
		}))
		for _, route := range api.CalendarSubscriptionRoutes {
			mux.Handle(route, calendarSubscriptionHandler)
		}

		// An assistant's call carries no signed-in request, so its mail session is opened for the
		// connection's user named outright, the same way resolveIMAPEngine opens one.
		resolveForAssistant := func(ctx context.Context, userID, accountID string) (mcp.MailReader, error) {
			account, err := store.GetMailAccount(ctx, userID, accountID)
			if err != nil {
				return nil, err
			}
			if account.CredentialStatus == auth.CredentialStatusNeedsUpdate {
				return nil, errStoredPasswordRefused
			}
			cfg, err := imapSessionConfig(creds, dialFor, account)
			if err != nil {
				return nil, err
			}
			if imapPool != nil {
				return imapPool.Lease(ctx, userID, cfg)
			}
			statuses.seed(accountID, account.CredentialStatus)
			done, err := statuses.start(userID, cfg)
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
		if err := mountAssistants(assistantDeps{
			brandFor:     brands.BrandForPerson,
			brandForHost: brands.BrandForHost,
			mux:          mux,
			operator:     operatorConfig,
			service:      authService,
			store:        store,
			dbPool:       dbPool,
			requireUser: func(h http.Handler) http.Handler {
				return api.RequireAccessToken(tokens, accessCheck)(h)
			},
			resolve:    resolveForAssistant,
			draftLocks: draftLocks,
			jobs:       jobs,
			logger:     logger,
		}); err != nil {
			logger.Error("could not start assistant connections", "error", err)
			os.Exit(1)
		}
	}

	addr := os.Getenv("EIGENPOST_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	// The frontend, registered last as the catch-all so every API route above wins: the built files
	// when EIGENPOST_WEB_DIR names them (the production image), or the Vite dev server when
	// EIGENPOST_DEV_FRONTEND names it (the dev stack).
	// The manifest and app icons depend on the address, so they are the brand's and not files of
	// the frontend; mounted here, neither the built files nor the dev proxy ever answers them.
	webDir, devFrontend := os.Getenv("EIGENPOST_WEB_DIR"), os.Getenv("EIGENPOST_DEV_FRONTEND")
	brandHandler := brand.Handler(brands, webDir)
	mux.Handle("GET /brand.js", brandHandler)
	mux.Handle("GET /brand/logo/{hash}", brandHandler)
	mux.Handle("GET /brand/icon/{hash}", brandHandler)
	mux.Handle("GET /brand/favicon/{hash}", brandHandler)
	mux.Handle("GET /manifest.webmanifest", brandHandler)
	mux.Handle("GET /apple-touch-icon.png", brandHandler)
	webmail, err := siteHandler(logger, "the frontend", "EIGENPOST_WEB_DIR", "EIGENPOST_DEV_FRONTEND", webDir, devFrontend, pagePolicy...)
	if err != nil {
		logger.Error("cannot serve the frontend", "error", err)
		os.Exit(1)
	}
	// The admin app, on its own hosts: a session there is its own, since the
	// session cookie names no domain. The hosts can change in the admin app,
	// and setup shows it on every host, so it's served whenever it's built.
	adminSite, err := siteHandler(logger, "the admin app", "EIGENPOST_ADMIN_WEB_DIR", "EIGENPOST_DEV_ADMIN_FRONTEND",
		os.Getenv("EIGENPOST_ADMIN_WEB_DIR"), os.Getenv("EIGENPOST_DEV_ADMIN_FRONTEND"), pagePolicy...)
	if err != nil {
		logger.Error("cannot serve the admin app", "error", err)
		os.Exit(1)
	}
	if adminSite == nil && (len(operatorConfig.AdminHosts()) > 0 || (setupState != nil && setupState.Needed())) {
		logger.Warn("the admin app has hosts or setup to show, but neither EIGENPOST_ADMIN_WEB_DIR nor EIGENPOST_DEV_ADMIN_FRONTEND is set: it has no pages", "hosts", operatorConfig.AdminHosts())
	}
	if webmail != nil || adminSite != nil {
		mux.Handle("/", web.ByHost(adminHere(operatorConfig, setupState), adminSite, webmail))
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
	if sievePool != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := sievePool.Close(closeCtx); err != nil {
			logger.Warn("closing ManageSieve connections timed out", "error", err)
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

// siteHandler serves one app's pages: its build from dir, or its dev server
// at dev; nil when neither is set. what, dirVar and devVar name it in logs
// and errors; opts set the built pages' policy.
func siteHandler(logger *slog.Logger, what, dirVar, devVar, dir, dev string, opts ...web.Option) (http.Handler, error) {
	switch {
	case dir != "" && dev != "":
		return nil, fmt.Errorf("%s and %s cannot both be set", dirVar, devVar)
	case dir != "":
		site, err := web.Handler(dir, opts...)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dirVar, err)
		}
		logger.Info("serving "+what, "dir", dir)
		return site, nil
	case dev != "":
		site, err := web.DevProxy(dev, logger)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", devVar, err)
		}
		logger.Info("proxying "+what, "target", dev)
		return site, nil
	}
	return nil, nil
}
