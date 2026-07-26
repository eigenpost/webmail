package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/api"
	"github.com/jimmy-yazji/imapio/backend/internal/config"
	"github.com/jimmy-yazji/imapio/backend/internal/imap"
	"github.com/jimmy-yazji/imapio/backend/internal/sieve"
	"github.com/jimmy-yazji/imapio/backend/internal/smtp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// --- IMAP Engine wiring (tasks.md T020) ---
	//
	// imap_handlers.go's NewImapHandlers takes a single imap.Engine, not a
	// per-accountID resolver/router (see its doc comment: "this handler set
	// uses a single Engine regardless of the {accountID} path value" — that
	// was a deliberate, already-committed, already-tested scope boundary from
	// T018/T019 that this task must not retroactively change). Real
	// multi-account routing (accountID -> distinct live Session per request)
	// is therefore explicitly out of scope here and deferred to a future
	// task; what T020 wires up is: resolve ONE account's SessionConfig at
	// startup, connect ONE Session, and serve all /api/v1/accounts/* traffic
	// through it regardless of which {accountID} a caller names in the URL.
	//
	// IMAPIO_DEFAULT_ACCOUNT_ID picks which account's config
	// (IMAPIO_ACCOUNT_<ID>_* env vars, see internal/config/accounts.go)
	// backs that single Session. It defaults to "test" when unset, matching
	// quickstart.md §3's example (`curl .../accounts/test/folders` works
	// without the operator having to additionally set
	// IMAPIO_DEFAULT_ACCOUNT_ID=test). If the resulting account's config
	// can't be resolved (e.g. IMAPIO_ACCOUNT_TEST_* env vars are absent, as
	// in a CI/build-verification context that never sets IMAP credentials at
	// all), we log a warning and simply don't mount the IMAP routes — the
	// process keeps running and /healthz keeps working; only the
	// /api/v1/accounts/* routes are unavailable (a 404 from the bare mux)
	// until the operator supplies account config and restarts.
	accountID := os.Getenv("IMAPIO_DEFAULT_ACCOUNT_ID")
	if accountID == "" {
		accountID = "test"
		logger.Info("IMAPIO_DEFAULT_ACCOUNT_ID not set; defaulting", "accountID", accountID)
	}

	var session *imap.Session

	cfg, err := config.ResolveAccount(accountID)
	if err != nil {
		logger.Warn("could not resolve IMAP account config; IMAP routes will not be mounted",
			"accountID", accountID, "error", err)
	} else {
		session = &imap.Session{Logger: logger}

		// Startup connect gets a bounded timeout so a hung/unreachable IMAP
		// server can't stall server boot indefinitely. A failure here is
		// logged but NOT fatal (per the Constitution's degrade-gracefully
		// spirit and the existing ErrUnavailable->502 path): the handlers
		// are mounted regardless, so a down IMAP server at boot surfaces as
		// per-request 502 "imap_unavailable" responses rather than a crash.
		//
		// Caveat: Session has no automatic reconnect-on-first-use wired up
		// by any existing code (runCommand simply returns ErrUnavailable
		// when s.conn is nil). So if this startup Connect fails, every
		// subsequent request against this Session will keep failing with
		// 502 until the process is restarted. Adding a lazy-reconnect
		// wrapper would be a reasonable future enhancement but is beyond
		// T020's literal scope of "register routes and wire a real Engine
		// instance."
		connectCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := session.Connect(connectCtx, cfg)
		cancel()
		if err != nil {
			// Never log cfg.Secret.
			logger.Error("initial IMAP connect failed; requests will 502 until restart",
				"accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		} else {
			logger.Info("connected to IMAP account", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)
		}

		mux.Handle("/api/v1/accounts/", api.NewImapHandlers(session))
	}

	// --- SMTP Sender wiring (S019) ---
	//
	// Mirrors the IMAP wiring above: resolveConfig re-resolves the same
	// IMAPIO_DEFAULT_ACCOUNT_ID's SMTP config (IMAPIO_ACCOUNT_<ID>_SMTP_* env
	// vars, config.ResolveSMTPAccount) on every request rather than caching a
	// live connection at startup — unlike imap.Session, smtp.Client is
	// stateless/connects fresh per Send/Capabilities call (see Client's doc
	// comment), so there is no long-lived connection to establish or guard
	// at boot. If the account's SMTP config can't be resolved (e.g. the
	// IMAPIO_ACCOUNT_<ID>_SMTP_* env vars are absent), we log a warning and
	// don't mount the send route, matching the IMAP side's degrade-
	// gracefully behavior: the process keeps running and /healthz keeps
	// working; only POST /api/v1/accounts/*/messages is unavailable (a 404
	// from the bare mux) until the operator supplies config and restarts.
	if _, err := config.ResolveSMTPAccount(accountID); err != nil {
		logger.Warn("could not resolve SMTP account config; send route will not be mounted",
			"accountID", accountID, "error", err)
	} else {
		sender := &smtp.Client{Logger: logger}
		// Registered as the exact method+path pattern (not the bare
		// "/api/v1/accounts/" subtree prefix used above for the IMAP
		// handlers) so the two mux.Handle registrations don't collide: Go's
		// net/http.ServeMux rejects two registrations of the identical
		// pattern string, but a specific "METHOD /path" pattern coexists
		// fine alongside a broader subtree prefix, with the more specific
		// pattern taking precedence for matching requests.
		mux.Handle("POST /api/v1/accounts/{accountID}/messages", api.NewSmtpHandlers(sender, config.ResolveSMTPAccount))
	}

	// --- Sieve Manager wiring (G021) ---
	//
	// Mirrors the SMTP wiring above: resolveConfig re-resolves the same
	// IMAPIO_DEFAULT_ACCOUNT_ID's Sieve config (IMAPIO_ACCOUNT_<ID>_SIEVE_*
	// env vars, config.ResolveSieveAccount) on every request rather than
	// caching a live connection at startup — sieve.Client is
	// stateless/connects fresh per call, same as smtp.Client. Unlike the
	// IMAP/SMTP wiring, whether an individual account has Sieve configured
	// is normal per-account variation (config.ErrSieveNotConfigured, G011)
	// rather than a boot-time-only degrade signal, so — unlike the IMAP/SMTP
	// blocks above — the Sieve routes are mounted unconditionally here,
	// regardless of whether IMAPIO_DEFAULT_ACCOUNT_ID's own Sieve config
	// happens to resolve at boot. sieve_handlers.go's resolveSieveConfig
	// maps an unresolvable SieveConfig to a 404 sieve_not_configured
	// per-request JSON response (contracts/rest-api.md's Sieve Amendment),
	// which is the correct signal for "no Sieve here" on this protocol —
	// a bare-mux 404 with no JSON body (what a boot-time skip would produce
	// instead, as IMAP/SMTP's routes do) would be indistinguishable from a
	// typo'd URL and defeat the whole point of the typed error taxonomy.
	if _, err := config.ResolveSieveAccount(accountID); err != nil {
		logger.Warn("could not resolve Sieve account config for the default account; Sieve routes remain mounted and will report sieve_not_configured per-request",
			"accountID", accountID, "error", err)
	}
	manager := &sieve.Client{Logger: logger}
	mux.Handle("/api/v1/accounts/{accountID}/sieve/", api.NewSieveHandlers(manager, config.ResolveSieveAccount))

	addr := os.Getenv("IMAPIO_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	srv := &http.Server{
		Addr:    addr,
		Handler: api.WithCORS(mux),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("starting server", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if session != nil {
		if err := session.Close(shutdownCtx); err != nil {
			logger.Error("error closing IMAP session", "error", err)
		}
	}

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
}
