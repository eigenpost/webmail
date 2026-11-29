package main

import (
	"log/slog"
	"net"
	"net/http"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/provider"
	"github.com/imapio/webmail/backend/internal/secrets"
)

// mountProviderRoutes serves signing in through the configured providers.
// Without any, nothing is mounted and the routes answer 404.
func mountProviderRoutes(mux *http.ServeMux, logger *slog.Logger, providers map[string]*provider.Provider, cfg *config.Config,
	service auth.Service, keyring *secrets.Keyring, tokens *provider.Tokens, secureCookies bool) {
	if len(providers) == 0 {
		return
	}
	h := &api.ProviderHandlers{
		Service:   service,
		Providers: providers,
		Matcher:   provider.Matcher{Config: cfg, Resolver: net.DefaultResolver},
		Sealer:    keyring,
		Tokens:    tokens,
		// Address lookups are slowed as failed sign-ins are, per client.
		MatchLimit:    auth.NewLimiter(cfg.Limits().SignIn),
		SecureCookies: secureCookies,
		TrustProxy:    cfg.TrustedProxies(),
		Webmail:       cfg.WebmailAtHost,
	}
	handler := h.Handler()
	mux.Handle("GET /api/v1/auth/providers/", handler)
	logger.Info("sign-in through providers on", "providers", cfg.Providers())
}
