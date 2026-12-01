package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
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

// BrandAdminAuth is what the brand routes ask of the accounts: the role, and
// the people a brand can be given to.
type BrandAdminAuth interface {
	AdminCheck
	ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error)
}

// BrandAdmin is what the dashboard's brand routes act on.
type BrandAdmin struct {
	Auth   BrandAdminAuth
	Brands *brand.Store
	// Activity is the activity log changes are written to; nil for none.
	Activity ActivityLog
}

// BrandAdminRoutes are the patterns NewBrandAdminHandlers serves.
var BrandAdminRoutes = []string{
	"GET /api/v1/admin/brands",
	"POST /api/v1/admin/brands",
	"PUT /api/v1/admin/brands/{id}",
	"DELETE /api/v1/admin/brands/{id}",
	"PUT /api/v1/admin/brands/{id}/assignments",
}

// NewBrandAdminHandlers serves the named brands in the dashboard and what
// each is given to.
func NewBrandAdminHandlers(d BrandAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(BrandAdminRoutes[0], adminOnly(d.Auth, d.list))
	mux.Handle(BrandAdminRoutes[1], adminOnly(d.Auth, d.create))
	mux.Handle(BrandAdminRoutes[2], adminOnly(d.Auth, d.update))
	mux.Handle(BrandAdminRoutes[3], adminOnly(d.Auth, d.remove))
	mux.Handle(BrandAdminRoutes[4], adminOnly(d.Auth, d.assign))
	return mux
}

// brandJSON is a brand as the contract shows it.
func brandJSON(l brand.Listed) map[string]any {
	out := map[string]any{
		"id": l.ID, "name": l.Brand.Name, "accent": nil, "radius": nil, "logoUrl": nil, "source": l.Source,
		"hosts": nonNil(l.Hosts), "domains": nonNil(l.Domains), "users": nonNil(l.Users),
	}
	if accent := l.Brand.BrandAccent(); accent != "" {
		out["accent"] = accent
	}
	if l.Brand.Radius != "" {
		out["radius"] = l.Brand.Radius
	}
	if l.Brand.LogoURL != "" {
		out["logoUrl"] = l.Brand.LogoURL
	}
	return out
}

func (d BrandAdmin) list(w http.ResponseWriter, _ *http.Request, _ string) {
	listed := d.Brands.List()
	out := make([]map[string]any, 0, len(listed))
	for _, l := range listed {
		out = append(out, brandJSON(l))
	}
	writeJSON(w, http.StatusOK, out)
}

// writeBrandError answers the store's refusals as the contract names them.
func writeBrandError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, brand.ErrNoBrand):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such brand"})
	case errors.Is(err, brand.ErrFromFile):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "brand_from_file", "message": "This brand is set in the operator file."})
	case errors.Is(err, brand.ErrNameTaken):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "brand_name_taken", "message": "Another brand has this name."})
	default:
		writeInternalError(w, r, err)
	}
}

// answerBrand answers the brand with id as it is now.
func (d BrandAdmin) answerBrand(w http.ResponseWriter, r *http.Request, status int, id string) {
	l, ok := d.Brands.Listed(id)
	if !ok {
		writeInternalError(w, r, errors.New("admin: a brand just saved isn't served"))
		return
	}
	writeJSON(w, status, brandJSON(l))
}

// maxBrandForm is the logo and room for the other fields.
const maxBrandForm = brand.MaxLogo + 16<<10

// brandForm reads a brand's multipart fields over keep, the stored brand
// being edited (zero for a new one), answering any problem itself.
func brandForm(w http.ResponseWriter, r *http.Request, keep brand.Row) (brand.Row, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBrandForm)
	if err := r.ParseMultipartForm(maxBrandForm); err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxBrandForm)
			return brand.Row{}, false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Send the brand as a multipart form."})
		return brand.Row{}, false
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
		return brand.Row{}, false
	}
	row := brand.Row{ID: keep.ID, Name: name, Accent: accent, Radius: radius, Logo: keep.Logo, LogoType: keep.LogoType}
	if r.FormValue("removeLogo") == "true" {
		row.Logo, row.LogoType = nil, ""
	}
	file, _, err := r.FormFile("logo")
	switch {
	case errors.Is(err, http.ErrMissingFile):
	case err != nil:
		writeInvalid(w, "logo", "The logo couldn't be read.")
		return brand.Row{}, false
	default:
		data, readErr := io.ReadAll(io.LimitReader(file, brand.MaxLogo+1))
		if closeErr := file.Close(); readErr == nil {
			readErr = closeErr
		}
		if readErr != nil {
			writeInvalid(w, "logo", "The logo couldn't be read.")
			return brand.Row{}, false
		}
		logoType, err := brand.CheckLogo(data)
		var refused *brand.ErrLogo
		if errors.As(err, &refused) {
			writeInvalid(w, "logo", refused.Reason)
			return brand.Row{}, false
		}
		if err != nil {
			writeInternalError(w, r, err)
			return brand.Row{}, false
		}
		row.Logo, row.LogoType = data, logoType
	}
	return row, true
}

func (d BrandAdmin) create(w http.ResponseWriter, r *http.Request, adminID string) {
	row, ok := brandForm(w, r, brand.Row{})
	if !ok {
		return
	}
	row.UpdatedBy = adminID
	id, err := d.Brands.Create(r.Context(), row)
	if err != nil {
		writeBrandError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.create", row.Name, "brand", id, "logo", len(row.Logo) > 0)
	d.answerBrand(w, r, http.StatusCreated, id)
}

// pathBrand is the dashboard brand the path names, or false after answering
// 409 for a file brand or 404 for none.
func (d BrandAdmin) pathBrand(w http.ResponseWriter, r *http.Request) (brand.Row, bool) {
	id := r.PathValue("id")
	if _, ok := d.Brands.Listed(id); ok && brand.IsFileID(id) {
		writeBrandError(w, r, brand.ErrFromFile)
		return brand.Row{}, false
	}
	row, ok := d.Brands.Stored(id)
	if !ok {
		writeBrandError(w, r, brand.ErrNoBrand)
		return brand.Row{}, false
	}
	return row, true
}

func (d BrandAdmin) update(w http.ResponseWriter, r *http.Request, adminID string) {
	stored, ok := d.pathBrand(w, r)
	if !ok {
		return
	}
	row, ok := brandForm(w, r, stored)
	if !ok {
		return
	}
	row.UpdatedBy = adminID
	if err := d.Brands.Update(r.Context(), row); err != nil {
		writeBrandError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.set", row.Name, "brand", row.ID, "logo", len(row.Logo) > 0)
	d.answerBrand(w, r, http.StatusOK, row.ID)
}

func (d BrandAdmin) remove(w http.ResponseWriter, r *http.Request, adminID string) {
	stored, ok := d.pathBrand(w, r)
	if !ok {
		return
	}
	if err := d.Brands.Delete(r.Context(), stored.ID); err != nil {
		writeBrandError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.remove", stored.Name, "brand", stored.ID)
	w.WriteHeader(http.StatusNoContent)
}

// assignmentNames lower-cases and checks a list of hosts or domains, or
// answers 400 naming field.
func assignmentNames(w http.ResponseWriter, field string, in []string) ([]string, bool) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		name := normalDomain(raw)
		if name == "" || strings.ContainsAny(name, "@/:\\ \t") || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
			writeInvalid(w, field, "Enter names such as mail.example.com.")
			return nil, false
		}
		out = append(out, name)
	}
	return out, true
}

func (d BrandAdmin) assign(w http.ResponseWriter, r *http.Request, adminID string) {
	stored, ok := d.pathBrand(w, r)
	if !ok {
		return
	}
	var body struct {
		Hosts   []string `json:"hosts"`
		Domains []string `json:"domains"`
		Users   []string `json:"users"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	hosts, ok := assignmentNames(w, "hosts", body.Hosts)
	if !ok {
		return
	}
	domains, ok := assignmentNames(w, "domains", body.Domains)
	if !ok {
		return
	}
	users := make([]string, 0, len(body.Users))
	if len(body.Users) > 0 {
		people, err := d.Auth.ListUsers(r.Context(), adminID)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		known := make(map[string]bool, len(people))
		for _, p := range people {
			known[strings.ToLower(p.Address)] = true
		}
		for _, raw := range body.Users {
			address := strings.ToLower(strings.TrimSpace(raw))
			if !known[address] {
				writeInvalid(w, "users", "Give the brand to people who sign in to Imapio.")
				return
			}
			users = append(users, address)
		}
	}
	if err := d.Brands.Assign(r.Context(), stored.ID, hosts, domains, users); err != nil {
		writeBrandError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "brand.assign", stored.Name, "brand", stored.ID,
		"hosts", len(hosts), "domains", len(domains), "users", len(users))
	d.answerBrand(w, r, http.StatusOK, stored.ID)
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
