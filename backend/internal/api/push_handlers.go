package api

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/push"
)

// PushDeviceStore is the part of push.Store the device routes use.
type PushDeviceStore interface {
	Upsert(ctx context.Context, userID, sessionID, endpoint string, p256dh, authSecret []byte, origin string) error
	DeleteForUser(ctx context.Context, userID, endpoint string) (remaining int, err error)
}

// PushWatcher starts and stops watching a person's mail for push.
type PushWatcher interface {
	Ensure(userID string)
	Drop(userID string)
}

// PushConfig is what the push routes need.
type PushConfig struct {
	// Enabled is false when the operator turned push off, or the server
	// can't watch mail (no connection pool): devices can't be added then.
	Enabled bool
	// PublicKey is the install's VAPID public key, base64url; unused when
	// not Enabled.
	PublicKey string
	Devices   PushDeviceStore
	// Watcher is told about devices added and removed; nil when not Enabled.
	Watcher PushWatcher
	// CurrentUser resolves a session cookie's token (auth.Service's
	// CurrentUser). A device belongs to the session it was added from, so
	// signing that session out removes it.
	CurrentUser func(ctx context.Context, token string) (auth.User, error)
	// Origin is the webmail address the browser subscribed at, from the
	// request's Host; the push service sees it as the sender's contact.
	Origin func(host string) string
}

// NewPushHandlers serves GET /api/v1/push/key and PUT and DELETE
// /api/v1/push/devices. Mount it behind
// RequireAccessToken: the user always comes from the request context.
func NewPushHandlers(cfg PushConfig) http.Handler {
	if cfg.Origin == nil {
		cfg.Origin = func(host string) string { return "https://" + strings.ToLower(host) }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/push/key", handlePushKey(cfg))
	mux.HandleFunc("PUT /api/v1/push/devices", handlePutPushDevice(cfg))
	mux.HandleFunc("DELETE /api/v1/push/devices", handleDeletePushDevice(cfg))
	return mux
}

func handlePushKey(cfg PushConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFromContext(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if !cfg.Enabled {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "publicKey": cfg.PublicKey})
	}
}

type pushDeviceBody struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

const (
	p256dhBytes = 65
	authBytes   = 16
)

func handlePutPushDevice(cfg PushConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if !cfg.Enabled {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "push_disabled",
				"message": "push notifications are turned off on this server",
			})
			return
		}
		// The device is tied to the browser's session, which the access
		// token doesn't name: the session cookie does, and it must be the
		// same person's.
		cookie, err := r.Cookie(auth.SessionCookieName)
		if err != nil || cookie.Value == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		sessionUser, err := cfg.CurrentUser(r.Context(), cookie.Value)
		if err != nil || sessionUser.ID != user.ID {
			if err != nil && !errors.Is(err, auth.ErrUnauthenticated) && r.Context().Err() == nil {
				slog.Default().ErrorContext(r.Context(), "api: push: reading the session failed", "error", err)
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		// The device is the session's, read afresh: a token minted before
		// the second factor was required doesn't carry it.
		if sessionUser.SecondFactorSetup {
			writeSetupRequired(w)
			return
		}

		var req pushDeviceBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if err := push.CheckEndpoint(req.Endpoint); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "push_endpoint_refused",
				"message": "the endpoint is not on a known push service",
			})
			return
		}
		p256dh, ok := decodeKey(req.Keys.P256dh, p256dhBytes)
		if ok {
			// A key of the right length that isn't a point on the curve
			// would fail every push to the device.
			_, err := ecdh.P256().NewPublicKey(p256dh)
			ok = err == nil
		}
		authSecret, authOK := decodeKey(req.Keys.Auth, authBytes)
		if !ok || !authOK {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "keys.p256dh must be a 65-byte P-256 public key and keys.auth 16 bytes, base64url",
			})
			return
		}

		sessionID := auth.HashSessionToken(cookie.Value)
		if err := cfg.Devices.Upsert(r.Context(), user.ID, sessionID, req.Endpoint, p256dh, authSecret, cfg.Origin(r.Host)); err != nil {
			writePushError(w, r, "save device", err)
			return
		}
		if cfg.Watcher != nil {
			cfg.Watcher.Ensure(user.ID)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type pushEndpointBody struct {
	Endpoint string `json:"endpoint"`
}

// handleDeletePushDevice removes one of the person's devices. It works with
// push turned off too, so a browser can still tidy up after itself.
func handleDeletePushDevice(cfg PushConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req pushEndpointBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if req.Endpoint == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "endpoint is required",
			})
			return
		}
		remaining, err := cfg.Devices.DeleteForUser(r.Context(), user.ID, req.Endpoint)
		if err != nil {
			writePushError(w, r, "delete device", err)
			return
		}
		if remaining == 0 && cfg.Watcher != nil {
			cfg.Watcher.Drop(user.ID)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeKey reads a browser's base64url key, with or without padding, and
// checks its length.
func decodeKey(s string, size int) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil || len(b) != size {
		return nil, false
	}
	return b, true
}

// writePushError logs a store failure and answers 500 internal_error
// without the database's error text.
func writePushError(w http.ResponseWriter, r *http.Request, op string, err error) {
	slog.Default().ErrorContext(r.Context(), "api: push: "+op+" failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": "push: " + op + " failed",
	})
}
