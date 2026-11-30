package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imapio/webmail/backend/internal/brand"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/provider"
)

// AdminCheck confirms the caller is an administrator now.
type AdminCheck interface {
	RequireAdministrator(ctx context.Context, userID string) error
}

// adminOnly lets only administrators through to fn.
func adminOnly(check AdminCheck, fn adminHandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if err := check.RequireAdministrator(r.Context(), caller.ID); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		fn(w, r, caller.ID)
	})
}

// BrandAdmin is what the dashboard's brand routes act on.
type BrandAdmin struct {
	Auth   AdminCheck
	Brands *brand.Store
	// Brandable reports whether a domain may have a brand: one the bundled
	// server serves or a `servers` entry names.
	Brandable func(domain string) bool
	// Activity is the activity log changes are written to; nil for none.
	Activity ActivityLog
}

// BrandAdminRoutes are the patterns NewBrandAdminHandlers serves.
var BrandAdminRoutes = []string{
	"GET /api/v1/admin/brands/{domain}",
	"PUT /api/v1/admin/brands/{domain}",
	"DELETE /api/v1/admin/brands/{domain}",
}

// NewBrandAdminHandlers serves each domain's brand in the dashboard.
func NewBrandAdminHandlers(d BrandAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(BrandAdminRoutes[0], adminOnly(d.Auth, d.get))
	mux.Handle(BrandAdminRoutes[1], adminOnly(d.Auth, d.put))
	mux.Handle(BrandAdminRoutes[2], adminOnly(d.Auth, d.remove))
	return mux
}

// brandDomain is the path's domain, or false after answering 404.
func (d BrandAdmin) brandDomain(w http.ResponseWriter, r *http.Request) (string, bool) {
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" || d.Brandable == nil || !d.Brandable(domain) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such domain"})
		return "", false
	}
	return domain, true
}

// brandJSON is a domain's served brand as the contract shows it.
func (d BrandAdmin) brandJSON(domain string) map[string]any {
	b, origin := d.Brands.Served(domain)
	out := map[string]any{"name": "", "accent": nil, "radius": nil, "logoUrl": nil, "source": origin}
	if b == nil {
		return out
	}
	out["name"] = b.Name
	if accent := b.BrandAccent(); accent != "" {
		out["accent"] = accent
	}
	if b.Radius != "" {
		out["radius"] = b.Radius
	}
	if b.LogoURL != "" {
		out["logoUrl"] = b.LogoURL
	}
	return out
}

func (d BrandAdmin) get(w http.ResponseWriter, r *http.Request, _ string) {
	domain, ok := d.brandDomain(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, d.brandJSON(domain))
}

// maxBrandForm is the logo and room for the other fields.
const maxBrandForm = brand.MaxLogo + 16<<10

func (d BrandAdmin) put(w http.ResponseWriter, r *http.Request, adminID string) {
	domain, ok := d.brandDomain(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBrandForm)
	if err := r.ParseMultipartForm(maxBrandForm); err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxBrandForm)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Send the brand as a multipart form."})
		return
	}
	defer func() {
		if err := r.MultipartForm.RemoveAll(); err != nil {
			slog.Default().WarnContext(r.Context(), "admin: removing an uploaded logo's temporary file failed", "error", err)
		}
	}()
	name := strings.TrimSpace(r.FormValue("name"))
	accent := strings.ToLower(strings.TrimSpace(r.FormValue("accent")))
	radius := strings.TrimSpace(r.FormValue("radius"))
	if field, message := config.BrandFieldsValid(name, accent, radius); field != "" {
		writeInvalid(w, field, message)
		return
	}
	row := brand.Row{Domain: domain, Name: name, Accent: accent, Radius: radius, UpdatedBy: adminID}
	if stored, ok := d.Brands.Stored(domain); ok && r.FormValue("removeLogo") != "true" {
		row.Logo, row.LogoType = stored.Logo, stored.LogoType
	}
	if r.FormValue("removeLogo") == "true" {
		row.Logo, row.LogoType = nil, ""
	}
	file, _, err := r.FormFile("logo")
	switch {
	case errors.Is(err, http.ErrMissingFile):
	case err != nil:
		writeInvalid(w, "logo", "The logo couldn't be read.")
		return
	default:
		data, readErr := io.ReadAll(io.LimitReader(file, brand.MaxLogo+1))
		if closeErr := file.Close(); readErr == nil {
			readErr = closeErr
		}
		if readErr != nil {
			writeInvalid(w, "logo", "The logo couldn't be read.")
			return
		}
		logoType, err := brand.CheckLogo(data)
		var refused *brand.ErrLogo
		if errors.As(err, &refused) {
			writeInvalid(w, "logo", refused.Reason)
			return
		}
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		row.Logo, row.LogoType = data, logoType
	}
	if err := d.Brands.Put(r.Context(), row); err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.set", domain, "logo", len(row.Logo) > 0)
	writeJSON(w, http.StatusOK, d.brandJSON(domain))
}

func (d BrandAdmin) remove(w http.ResponseWriter, r *http.Request, adminID string) {
	domain, ok := d.brandDomain(w, r)
	if !ok {
		return
	}
	err := d.Brands.Delete(r.Context(), domain)
	if errors.Is(err, brand.ErrNoBrand) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no brand set in the dashboard"})
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.remove", domain)
	w.WriteHeader(http.StatusNoContent)
}

// ProviderAdmin is what the dashboard's sign-in provider routes act on.
type ProviderAdmin struct {
	Auth      AdminCheck
	Providers *provider.Store
	// Webmails is every webmail address, for the redirect addresses.
	Webmails func() []string
	// Activity is the activity log changes are written to; nil for none.
	Activity ActivityLog
}

// ProviderAdminRoutes are the patterns NewProviderAdminHandlers serves.
var ProviderAdminRoutes = []string{
	"GET /api/v1/admin/providers",
	"POST /api/v1/admin/providers/{provider}/test",
	"PUT /api/v1/admin/providers/{provider}",
	"DELETE /api/v1/admin/providers/{provider}",
}

// NewProviderAdminHandlers serves the sign-in provider registrations in the
// dashboard.
func NewProviderAdminHandlers(d ProviderAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(ProviderAdminRoutes[0], adminOnly(d.Auth, d.list))
	mux.Handle(ProviderAdminRoutes[1], adminOnly(d.Auth, d.test))
	mux.Handle(ProviderAdminRoutes[2], adminOnly(d.Auth, d.put))
	mux.Handle(ProviderAdminRoutes[3], adminOnly(d.Auth, d.remove))
	return mux
}

// consoleURLs are where each provider's registration is made.
var consoleURLs = map[string]string{
	provider.Google:    "https://console.cloud.google.com/apis/credentials",
	provider.Microsoft: "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
}

func (d ProviderAdmin) providerJSON(v provider.View) map[string]any {
	redirects := []string{}
	if d.Webmails != nil {
		for _, webmail := range d.Webmails() {
			redirects = append(redirects, webmail+"/api/v1/auth/providers/"+v.Provider+"/callback")
		}
	}
	out := map[string]any{
		"provider": v.Provider, "configured": v.Origin != provider.OriginNone, "source": v.Origin,
		"clientId": nil, "tenant": nil, "secretSetAt": nil, "redirectUris": redirects, "consoleUrl": consoleURLs[v.Provider],
	}
	if v.ClientID != "" {
		out["clientId"] = v.ClientID
	}
	if v.Provider == provider.Microsoft && v.Tenant != "" {
		out["tenant"] = v.Tenant
	}
	if !v.SecretSetAt.IsZero() {
		out["secretSetAt"] = v.SecretSetAt.UTC().Format(time.RFC3339)
	}
	return out
}

func (d ProviderAdmin) list(w http.ResponseWriter, _ *http.Request, _ string) {
	out := []map[string]any{}
	for _, v := range d.Providers.List() {
		out = append(out, d.providerJSON(v))
	}
	writeJSON(w, http.StatusOK, out)
}

type providerBody struct {
	ClientID string  `json:"clientId"`
	Secret   string  `json:"secret"` // never logged
	Tenant   *string `json:"tenant"`
}

// providerRequest reads the path's provider and the body, answering any
// problem with them itself.
func providerRequest(w http.ResponseWriter, r *http.Request) (string, providerBody, string, bool) {
	name := r.PathValue("provider")
	if name != provider.Google && name != provider.Microsoft {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such provider"})
		return "", providerBody{}, "", false
	}
	var body providerBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return "", providerBody{}, "", false
	}
	body.ClientID = strings.TrimSpace(body.ClientID)
	if body.ClientID == "" {
		writeInvalid(w, "clientId", "Enter the client id.")
		return "", providerBody{}, "", false
	}
	tenant := ""
	if name == provider.Microsoft {
		tenant = config.DefaultMicrosoftTenant
		if body.Tenant != nil && strings.TrimSpace(*body.Tenant) != "" {
			tenant = strings.ToLower(strings.TrimSpace(*body.Tenant))
		}
		if !config.TenantValid(tenant) {
			writeInvalid(w, "tenant", "Use common, organizations, consumers, or a tenant's id or domain.")
			return "", providerBody{}, "", false
		}
	}
	return name, body, tenant, true
}

func (d ProviderAdmin) test(w http.ResponseWriter, r *http.Request, _ string) {
	name, body, tenant, ok := providerRequest(w, r)
	if !ok {
		return
	}
	problem, err := d.Providers.Test(r.Context(), name, body.ClientID, body.Secret, tenant)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := map[string]any{"ok": problem == "", "problem": nil}
	if problem != "" {
		out["problem"] = problem
	}
	writeJSON(w, http.StatusOK, out)
}

func (d ProviderAdmin) put(w http.ResponseWriter, r *http.Request, adminID string) {
	name, body, tenant, ok := providerRequest(w, r)
	if !ok {
		return
	}
	err := d.Providers.Put(r.Context(), name, body.ClientID, body.Secret, tenant, adminID)
	var failed *provider.ErrTestFailed
	if errors.As(err, &failed) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "provider_test_failed", "problem": failed.Problem, "message": "The provider refused these settings."})
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "provider.set", name, "clientId", body.ClientID, "newSecret", body.Secret != "")
	writeJSON(w, http.StatusOK, d.providerJSON(d.Providers.View(name)))
}

func (d ProviderAdmin) remove(w http.ResponseWriter, r *http.Request, adminID string) {
	name := r.PathValue("provider")
	err := d.Providers.Delete(r.Context(), name)
	if errors.Is(err, provider.ErrUnknownProvider) || errors.Is(err, provider.ErrNotSet) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "not set in the dashboard"})
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "provider.remove", name)
	w.WriteHeader(http.StatusNoContent)
}
