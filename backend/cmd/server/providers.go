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
// match is always there, so the app can show a recognised provider's
// button disabled; start and callback answer 404 for a provider that isn't
// configured.
func mountProviderRoutes(mux *http.ServeMux, logger *slog.Logger, providers *provider.Set, cfg *config.Config,
	service auth.Service, keyring *secrets.Keyring, tokens *provider.Tokens, secureCookies bool) {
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
		// On the admin app only administrators sign in, and no account is added there.
		IsAdminHost: cfg.IsAdminHost,
	}
	handler := h.Handler()
	mux.Handle("GET /api/v1/auth/providers/", handler)
	if !providers.Empty() {
		logger.Info("sign-in through providers on", "providers", providers.Names())
	}
}
