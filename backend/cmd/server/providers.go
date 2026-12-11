package main

import (
	"log/slog"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// mountProviderRoutes serves signing in through the configured providers.
// match is always there, so the app can show a recognised provider's
// button disabled; start and callback answer 404 for a provider that isn't
// configured. It returns the handlers, whose calendar access route is
// mounted with the account routes.
func mountProviderRoutes(mux *http.ServeMux, logger *slog.Logger, providers *provider.Set, cfg *config.Config,
	rules access.Evaluator, service auth.Service, keyring *secrets.Keyring, tokens *provider.Tokens, secureCookies bool) *api.ProviderHandlers {
	h := &api.ProviderHandlers{
		Service:   service,
		Providers: providers,
		Matcher:   provider.Matcher{Config: cfg, Resolver: rules.Resolver},
		Sealer:    keyring,
		Tokens:    tokens,
		// Address lookups are slowed as failed sign-ins are, per client.
		MatchLimit:    auth.NewLimiter(cfg.Limits().SignIn),
		SecureCookies: secureCookies,
		TrustProxy:    cfg.TrustedProxies(),
		Webmail:       cfg.WebmailAtHost,
		// The admin app takes only password sign-in, and no account is added there.
		IsAdminHost: cfg.IsAdminHost,
		External:    rules,
	}
	handler := h.Handler()
	mux.Handle("GET /api/v1/auth/providers/", handler)
	if !providers.Empty() {
		logger.Info("sign-in through providers on", "providers", providers.Names())
	}
	return h
}

// accessRules decides who may sign in and be added by the rules in force in
// cfg. MX answers recognise Google's and Microsoft's accounts on domains of
// their own, asked only when that could decide, and kept a while: the
// middleware asks on every request. The bundled server's domains are its own
// rule's, never an outside service's. mx nil recognises by domains alone.
func accessRules(cfg *config.Config, resolver *discovery.Resolver, mx provider.MXResolver) access.Evaluator {
	e := access.Evaluator{Config: cfg, Resolver: mx}
	if _, ok := cfg.Bundled(); ok {
		e.Bundled = resolver.ServesBundled
		// Until the bundled server answers, its domains aren't known: the
		// own-domains rule then neither signs anyone out nor calls a right
		// password wrong.
		e.BundledKnown = resolver.BundledKnown
	}
	return e
}
