package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/settings"
)

// ServerTester connects to a mail server's IMAP, SMTP and Sieve without
// signing in, and names the first that didn't answer as it should: "imap",
// "smtp" or "sieve", "" when all did.
type ServerTester func(ctx context.Context, server config.Server) string

// KeyInfo is one key of the secrets keyset.
type KeyInfo struct {
	ID        string
	CreatedAt time.Time
	Active    bool
}

// KeysAdmin lists and rotates the secrets keyset.
type KeysAdmin interface {
	List(ctx context.Context) ([]KeyInfo, error)
	// Resealing reports whether stored secrets are being sealed again.
	Resealing() bool
	// Rotate adds a new active key and seals every stored secret with it in
	// the background. It returns the new key's id.
	Rotate(ctx context.Context) (string, error)
}

// SettingsAdmin is what the admin app's settings and keys routes act on.
type SettingsAdmin struct {
	Auth     AdminCheck
	Settings *settings.Store
	Activity ActivityLog
	// Test checks a mail server for the mailServers setting.
	Test ServerTester
	// AdminHosts, when set, gives the admin app's hosts in force to the
	// bundled mail server's web server before they are kept; nil without
	// one.
	AdminHosts func(ctx context.Context, hosts []string) error
	// Changed, when set, hears of each setting kept: setup moves on when its
	// screens are answered.
	Changed func(ctx context.Context, key string)
	Keys    KeysAdmin
}

// SettingsAdminRoutes are the patterns NewSettingsAdminHandlers serves.
var SettingsAdminRoutes = []string{
	"GET /api/v1/admin/settings",
	"PUT /api/v1/admin/settings/{key}",
	"DELETE /api/v1/admin/settings/{key}",
	"POST /api/v1/admin/settings/mailServers/test",
	"GET /api/v1/admin/keys",
	"POST /api/v1/admin/keys/rotate",
}

// NewSettingsAdminHandlers serves the settings the operator file holds, and
// the keys that seal stored secrets.
func NewSettingsAdminHandlers(d SettingsAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(SettingsAdminRoutes[0], adminOnly(d.Auth, d.list))
	mux.Handle(SettingsAdminRoutes[1], adminOnly(d.Auth, d.put))
	mux.Handle(SettingsAdminRoutes[2], adminOnly(d.Auth, d.remove))
	mux.Handle(SettingsAdminRoutes[3], adminOnly(d.Auth, d.testServer))
	mux.Handle(SettingsAdminRoutes[4], adminOnly(d.Auth, d.listKeys))
	mux.Handle(SettingsAdminRoutes[5], adminOnly(d.Auth, d.rotateKeys))
	return mux
}

func (d SettingsAdmin) list(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSON(w, http.StatusOK, d.Settings.All())
}

func writeSettingNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such setting"})
}

// writeSettingError answers a value the settings can't take, or a failure.
func writeSettingError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *config.SettingError
	switch {
	case errors.Is(err, settings.ErrUnknownKey):
		writeSettingNotFound(w)
	case errors.As(err, &invalid):
		field := invalid.Field
		if field == "" {
			field = invalid.Key
		}
		writeInvalid(w, field, invalid.Reason)
	default:
		writeInternalError(w, r, err)
	}
}

func (d SettingsAdmin) put(w http.ResponseWriter, r *http.Request, adminID string) {
	key := r.PathValue("key")
	if _, err := d.Settings.Get(key); err != nil {
		writeSettingError(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return
		}
		writeInvalid(w, key, "The value couldn't be read.")
		return
	}
	if key == config.KeyAdminHosts && d.AdminHosts != nil {
		var v settings.AdminHosts
		if err := json.Unmarshal(body, &v); err != nil {
			writeInvalid(w, key, "not a valid value")
			return
		}
		hosts, err := config.NewAdminHosts(v.Hosts)
		if err != nil {
			writeSettingError(w, r, err)
			return
		}
		// The mail server serves them first, so a host is never named
		// without a web server behind it.
		if err := d.AdminHosts(r.Context(), hosts); err != nil {
			var rejected *mailadmin.ErrRejected
			if errors.As(err, &rejected) {
				writeInvalid(w, "hosts", rejected.Reason)
				return
			}
			writeMailAdminError(w, r, err)
			return
		}
	}
	entry, err := d.Settings.Put(r.Context(), key, body, adminID)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings."+key, "")
	if d.Changed != nil {
		d.Changed(r.Context(), key)
	}
	writeJSON(w, http.StatusOK, entry)
}

// remove puts the file's value, or the default, back in force; it answers
// the setting as it then is.
func (d SettingsAdmin) remove(w http.ResponseWriter, r *http.Request, adminID string) {
	key := r.PathValue("key")
	entry, err := d.Settings.Delete(r.Context(), key)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	if key == config.KeyAdminHosts && d.AdminHosts != nil {
		var hosts []string
		if v, ok := entry.Value.(settings.AdminHosts); ok {
			hosts = v.Hosts
		}
		if err := d.AdminHosts(r.Context(), hosts); err != nil {
			// The setting is back to the file's; the mail server catches up
			// when the hosts next change.
			slog.Default().ErrorContext(r.Context(), "admin: the mail server's web server keeps the old admin hosts", "error", err)
		}
	}
	audit(r, d.Activity, adminID, "settings."+key, "")
	writeJSON(w, http.StatusOK, entry)
}

func (d SettingsAdmin) testServer(w http.ResponseWriter, r *http.Request, _ string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return
		}
		writeInvalid(w, "server", "The server couldn't be read.")
		return
	}
	var v settings.Server
	if err := json.Unmarshal(body, &v); err != nil {
		writeInvalid(w, "server", "not a valid server")
		return
	}
	server, err := v.Check(config.KeyMailServers, "")
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	which := d.Test(r.Context(), server)
	writeJSON(w, http.StatusOK, map[string]any{"ok": which == "", "which": orNull(which)})
}

func (d SettingsAdmin) listKeys(w http.ResponseWriter, r *http.Request, _ string) {
	keys, err := d.Keys.List(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"id": k.ID, "createdAt": rfc3339(k.CreatedAt), "active": k.Active})
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out, "resealing": d.Keys.Resealing()})
}

func (d SettingsAdmin) rotateKeys(w http.ResponseWriter, r *http.Request, adminID string) {
	id, err := d.Keys.Rotate(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "keys.rotate", id)
	w.WriteHeader(http.StatusAccepted)
}
