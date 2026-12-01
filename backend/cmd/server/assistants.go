package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/mcp"
	"github.com/imapio/webmail/backend/internal/oauth"
	"github.com/jackc/pgx/v5/pgxpool"
)

// assistantDeps is what the assistant routes need from the rest of the server.
type assistantDeps struct {
	mux      *http.ServeMux
	operator *config.Config
	// brandFor is the brand of the person signing in with an address: theirs,
	// else their domain's, the dashboard's over the file's.
	brandFor func(address string) *config.Brand
	// brandForHost is the brand of the address at a host, from the same store.
	brandForHost func(host string) *config.Brand
	service      auth.Service
	store        auth.Store
	dbPool       *pgxpool.Pool
	requireUser  func(http.Handler) http.Handler
	resolve      mcp.Resolver
	// draftLocks are the app's draft endpoints' locks, so an assistant's
	// update and an autosave of the same draft don't interleave.
	draftLocks *api.AccountLocks
	jobs       context.Context
	logger     *slog.Logger
}

// mountAssistants serves assistant connections: the Settings endpoints, /mcp where assistants
// call their tools, and the sign-in a web assistant connects with. Activity older than the
// operator's keep setting is pruned while the server runs.
func mountAssistants(d assistantDeps) error {
	// The Postgres store keeps assistant connections too; the auth Store interface leaves them out
	// so the other stores it stands for needn't.
	assistantStore, ok := d.store.(auth.AssistantStore)
	if !ok {
		return fmt.Errorf("the database store keeps no assistant connections")
	}
	assistants := auth.NewAssistants(assistantStore)

	settings := d.requireUser(api.NewAssistantHandlers(assistants, d.service, d.operator.AssistantsAllowed, webmailForRequest(d.operator)))
	d.mux.Handle("GET /api/v1/assistants", settings)
	d.mux.Handle("POST /api/v1/assistants", settings)
	d.mux.Handle("PATCH /api/v1/assistants/{id}", settings)
	d.mux.Handle("POST /api/v1/assistants/{id}/revoke", settings)
	d.mux.Handle("DELETE /api/v1/assistants/{id}", settings)
	d.mux.Handle("GET /api/v1/assistants/{id}/activity", settings)

	// A draft's attribution and forward lines are worded as the person's
	// notifications are.
	preferences := pushPreferences(d.store, d.brandFor)
	tools, err := mcp.NewHandler(mcp.Options{
		Assistants: assistants,
		People:     d.service,
		Operator:   d.operator,
		Resolve:    d.resolve,
		Signatures: d.store,
		Language: func(ctx context.Context, userID string) (string, error) {
			lang, _, err := preferences(ctx, userID)
			return lang, err
		},
		LockDrafts:     d.draftLocks.Lock,
		Site:           webmailForRequest(d.operator),
		CallsPerMinute: d.operator.Assistants().CallsPerMinute,
		Logger:         d.logger,
	})
	if err != nil {
		return fmt.Errorf("assistant endpoint: %w", err)
	}
	d.mux.Handle("/mcp", tools)

	signIn, err := oauth.New(oauth.Options{
		// Only a configured address counts here: the issuer must be the very origin the assistant
		// connected to, so a host with no webmail of its own has no sign-in.
		Site:   webmailAtRequestHost(d.operator),
		Config: d.operator,
		// The same brands as every other page, the dashboard's over the file's.
		BrandForHost: d.brandForHost,
		Connections:  assistants,
		People:       d.service,
		Clients:      oauth.NewPostgresClients(d.dbPool),
		User:         api.UserFromContext,
		ClientIP: func(r *http.Request) netip.Addr {
			return api.ClientIP(r, d.operator.TrustedProxies())
		},
		Logger: d.logger,
	})
	if err != nil {
		return fmt.Errorf("assistant sign-in: %w", err)
	}
	public := signIn.Handler()
	for _, route := range []string{
		"GET /.well-known/oauth-protected-resource",
		"GET /.well-known/oauth-protected-resource/mcp",
		"GET /.well-known/oauth-authorization-server",
		"POST /oauth/register",
		"GET /oauth/authorize",
		"POST /oauth/token",
	} {
		d.mux.Handle(route, public)
	}
	d.mux.Handle("/api/v1/oauth/requests/", d.requireUser(signIn.ConsentHandler()))

	go mcp.PruneLoop(d.jobs, assistants, d.operator.Assistants().KeepActivity, d.logger)
	return nil
}

// webmailAtRequestHost is the configured webmail address served at the request's host, without a
// trailing slash, or "" when none is. The Host header is only matched, never echoed.
func webmailAtRequestHost(operator *config.Config) func(r *http.Request) string {
	return func(r *http.Request) string {
		address, ok := operator.WebmailAtHost(r.Host)
		if !ok {
			return ""
		}
		return strings.TrimRight(address, "/")
	}
}

// webmailForRequest is webmailAtRequestHost, falling back to the default webmail address, for the
// address shown in Settings and named in a refusal.
func webmailForRequest(operator *config.Config) func(r *http.Request) string {
	at := webmailAtRequestHost(operator)
	return func(r *http.Request) string {
		if address := at(r); address != "" {
			return address
		}
		return strings.TrimRight(operator.Webmail(), "/")
	}
}
