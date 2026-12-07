package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/brand"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/provider"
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

// brandJSON is a brand as the contract shows it: unset fields are null.
func brandJSON(l brand.Listed) map[string]any {
	b := l.Brand
	out := map[string]any{
		"id": l.ID, "name": b.Name, "language": nullable(b.Language),
		"accent": nullable(b.BrandAccent()), "accentDark": nullable(b.BrandAccentDark()), "radius": nullable(b.Radius),
		"logoHeight": nil, "surfaces": nil, "surfacesLight": nil,
		"logoUrl": nullable(b.LogoURL), "logoDarkUrl": nullable(b.LogoDarkURL), "iconUrl": nullable(b.IconURL()),
		"faviconUrl": nullable(b.FaviconURL),
		"hosts":      nonNil(l.Hosts), "domains": nonNil(l.Domains), "users": nonNil(l.Users),
	}
	if b.LogoHeight != 0 {
		out["logoHeight"] = b.LogoHeight
	}
	if b.Surfaces != nil {
		out["surfaces"] = b.Surfaces
	}
	if b.SurfacesLight != nil {
		out["surfacesLight"] = b.SurfacesLight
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

// maxBrandForm is every file a brand takes and room for the other fields.
const maxBrandForm = 2*brand.MaxLogo + config.MaxBrandIcon + brand.MaxFavicon + 16<<10

// brandFile is one file field of the brand form.
type brandFile struct {
	field, remove, what string
	max                 int
	// check returns the file's type, or a *brand.ErrLogo saying why not.
	check    func([]byte) (string, error)
	data     *[]byte
	dataType *string
}

// readBrandFile replaces f's stored file with an uploaded one, or drops it on
// its remove flag, answering any problem itself.
func readBrandFile(w http.ResponseWriter, r *http.Request, f brandFile) bool {
	if r.FormValue(f.remove) == "true" {
		*f.data = nil
		if f.dataType != nil {
			*f.dataType = ""
		}
	}
	file, _, err := r.FormFile(f.field)
	switch {
	case errors.Is(err, http.ErrMissingFile):
		return true
	case err != nil:
		writeInvalid(w, f.field, "The "+f.what+" couldn't be read.")
		return false
	}
	data, readErr := io.ReadAll(io.LimitReader(file, int64(f.max)+1))
	if closeErr := file.Close(); readErr == nil {
		readErr = closeErr
	}
	if readErr != nil {
		writeInvalid(w, f.field, "The "+f.what+" couldn't be read.")
		return false
	}
	contentType, err := f.check(data)
	var refused *brand.ErrLogo
	if errors.As(err, &refused) {
		writeInvalid(w, f.field, refused.Reason)
		return false
	}
	if err != nil {
		writeInternalError(w, r, err)
		return false
	}
	*f.data = data
	if f.dataType != nil {
		*f.dataType = contentType
	}
	return true
}

// checkIcon takes an app icon by the operator file's rules.
func checkIcon(data []byte) (string, error) {
	if problem := config.CheckBrandIcon(data); problem != "" {
		return "", &brand.ErrLogo{Reason: problem}
	}
	return "image/png", nil
}

// surfacesField reads one mode's surfaces, a JSON object, answering any
// problem itself; nil when the field is empty.
func surfacesField(w http.ResponseWriter, r *http.Request, field string, light bool) (*config.BrandSurfaces, bool) {
	raw := strings.TrimSpace(r.FormValue(field))
	if raw == "" || raw == "null" {
		return nil, true
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var s config.BrandSurfaces
	if err := dec.Decode(&s); err != nil {
		writeInvalid(w, field, "Send the colours as a JSON object of surface names.")
		return nil, false
	}
	if bad, message := config.SurfacesValid(field, &s, light); bad != "" {
		writeInvalid(w, bad, message)
		return nil, false
	}
	return &s, true
}

// brandForm reads a brand's multipart fields over keep, the stored brand
// being edited (zero for a new one), answering any problem itself. Fields
// left out are unset; files left out stay as they were.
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
			slog.Default().WarnContext(r.Context(), "admin: removing an uploaded file's temporary copy failed", "error", err)
		}
	}()
	name := strings.TrimSpace(r.FormValue("name"))
	accent := strings.ToLower(strings.TrimSpace(r.FormValue("accent")))
	accentDark := strings.ToLower(strings.TrimSpace(r.FormValue("accentDark")))
	radius := strings.TrimSpace(r.FormValue("radius"))
	if field, message := config.BrandFieldsValid(name, accent, accentDark, radius); field != "" {
		writeInvalid(w, field, message)
		return brand.Row{}, false
	}
	language, ok := config.LanguageValid(r.FormValue("language"))
	if !ok {
		writeInvalid(w, "language", "Use the code of a language Eigenpost has, such as en or de.")
		return brand.Row{}, false
	}
	logoHeight := 0
	if raw := strings.TrimSpace(r.FormValue("logoHeight")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < config.MinLogoHeight || n > config.MaxLogoHeight {
			writeInvalid(w, "logoHeight", fmt.Sprintf("Use a height from %d to %d.", config.MinLogoHeight, config.MaxLogoHeight))
			return brand.Row{}, false
		}
		logoHeight = n
	}
	surfaces, ok := surfacesField(w, r, "surfaces", false)
	if !ok {
		return brand.Row{}, false
	}
	surfacesLight, ok := surfacesField(w, r, "surfacesLight", true)
	if !ok {
		return brand.Row{}, false
	}
	row := keep
	row.Name, row.Accent, row.AccentDark, row.Radius = name, accent, accentDark, radius
	row.LogoHeight, row.Surfaces, row.SurfacesLight, row.Language = logoHeight, surfaces, surfacesLight, language
	for _, f := range []brandFile{
		{field: "logo", remove: "removeLogo", what: "logo", max: brand.MaxLogo, check: brand.CheckLogo, data: &row.Logo, dataType: &row.LogoType},
		{field: "logoDark", remove: "removeLogoDark", what: "logo", max: brand.MaxLogo, check: brand.CheckLogo, data: &row.LogoDark, dataType: &row.LogoDarkType},
		{field: "icon", remove: "removeIcon", what: "icon", max: config.MaxBrandIcon, check: checkIcon, data: &row.Icon},
		{field: "favicon", remove: "removeFavicon", what: "favicon", max: brand.MaxFavicon, check: brand.CheckFavicon, data: &row.Favicon, dataType: &row.FaviconType},
	} {
		if !readBrandFile(w, r, f) {
			return brand.Row{}, false
		}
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

// pathBrand is the brand the path names, or false after answering 404.
func (d BrandAdmin) pathBrand(w http.ResponseWriter, r *http.Request) (brand.Row, bool) {
	row, ok := d.Brands.Stored(r.PathValue("id"))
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
				writeInvalid(w, "users", "Give the brand to people who sign in to Eigenpost.")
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
	// DirectoryID is the app's own Microsoft directory, which a tenant
	// naming many directories is tested in. It is never stored.
	DirectoryID string `json:"directoryId"`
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
		body.DirectoryID = strings.ToLower(strings.TrimSpace(body.DirectoryID))
	}
	return name, body, tenant, true
}

// writeNoDirectory answers a Microsoft registration serving many directories
// that came without its app's own directory to test in.
func writeNoDirectory(w http.ResponseWriter) {
	writeInvalid(w, "directoryId", "Enter the app's directory (tenant) id.")
}

func (d ProviderAdmin) test(w http.ResponseWriter, r *http.Request, _ string) {
	name, body, tenant, ok := providerRequest(w, r)
	if !ok {
		return
	}
	problem, err := d.Providers.Test(r.Context(), name, body.ClientID, body.Secret, tenant, body.DirectoryID)
	if errors.Is(err, provider.ErrDirectoryNeeded) {
		writeNoDirectory(w)
		return
	}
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
	err := d.Providers.Put(r.Context(), name, body.ClientID, body.Secret, tenant, body.DirectoryID, adminID)
	if errors.Is(err, provider.ErrDirectoryNeeded) {
		writeNoDirectory(w)
		return
	}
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
