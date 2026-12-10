//go:build integration

package main

// Adding a device against the test network's mox and a real PostgreSQL: the
// link is made through the webmail's own route, the profile downloaded as a
// device would, and the link closed with its unused app password. Nothing here
// prints the profile, the token or the app password.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/devicesetup"
)

func TestDeviceSetupAgainstMox(t *testing.T) {
	r := newAppPasswordRig(t)
	links := devicesetup.NewStore(r.pool)
	setup := api.DeviceSetup{
		Service: r.tokens, Grants: r.svc, Links: links, Sealer: r.keyring,
		Origin: func(*http.Request) string { return "https://mail.example.com" },
	}
	mux := http.NewServeMux()
	mux.Handle(api.AppleLinkRoute, api.RequireAccessToken(r.signer, api.AccessCheck{})(api.RequireAccountOwnership(r.store.GetMailAccount)(
		api.NewAppleLinkHandler(setup))))
	mux.Handle(api.DeviceSetupRoute, api.NewDeviceSetupHandler(setup))

	body, err := json.Marshal(map[string]string{"grant": r.grant(t, auth.ActionAppPassword), "name": "iPhone", "scope": "both"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+r.account.ID+"/app-passwords/apple-link", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+r.login.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("apple-link: %d %s", rec.Code, errorCode(rec.Body.Bytes()))
	}
	var made struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expiresAt"`
		Signed    *bool     `json:"signed"`
		Password  *string   `json:"password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil {
		t.Fatal("apple-link: unreadable answer")
	}
	if made.ID == "" || made.Name != "iPhone" || made.Signed == nil || made.Password != nil || made.ExpiresAt.IsZero() ||
		!strings.HasPrefix(made.URL, "https://mail.example.com/device-setup/") {
		t.Fatalf("apple-link: id %q, name %q, signed set %v, password set %v, url on the origin %v",
			made.ID, made.Name, made.Signed != nil, made.Password != nil, strings.HasPrefix(made.URL, "https://mail.example.com/device-setup/"))
	}
	if !slices.Contains(ids(r.list(t)), made.ID) {
		t.Fatal("the device's app password isn't listed")
	}

	path := strings.TrimPrefix(made.URL, "https://mail.example.com")
	for i := range 2 {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-apple-aspen-config" {
			t.Fatalf("download %d: %d %q", i+1, rec.Code, rec.Header().Get("Content-Type"))
		}
		// Signed or not, the plist is inside as it is.
		if !bytes.Contains(rec.Body.Bytes(), []byte("PayloadContent")) {
			t.Fatalf("download %d: no configuration profile", i+1)
		}
	}

	// Closed unused: the link goes, and its app password with it.
	closer := devicesetup.Closer{Links: links, AppPasswords: r.tokens, Now: func() time.Time { return time.Now().Add(devicesetup.LinkOpen) }}
	closer.Close(context.Background())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("after closing: %d, want 404", rec.Code)
	}
	if slices.Contains(ids(r.list(t)), made.ID) {
		t.Error("the unused app password is still listed")
	}
	if strings.Contains(r.logs.String(), strings.TrimPrefix(path, "/device-setup/")) {
		t.Error("the token reached the log")
	}
}
