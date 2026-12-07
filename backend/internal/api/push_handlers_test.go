package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

type pushDevice struct {
	userID, sessionID, origin string
	p256dh, auth              []byte
}

// memPushDevices is a PushDeviceStore in memory, keyed by endpoint.
type memPushDevices struct {
	mu      sync.Mutex
	devices map[string]pushDevice
	fail    bool
}

func (m *memPushDevices) Upsert(ctx context.Context, userID, sessionID, endpoint string, p256dh, authSecret []byte, origin string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("database down")
	}
	m.devices[endpoint] = pushDevice{userID: userID, sessionID: sessionID, origin: origin, p256dh: p256dh, auth: authSecret}
	return nil
}

func (m *memPushDevices) DeleteForUser(ctx context.Context, userID, endpoint string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return 0, errors.New("database down")
	}
	if d, ok := m.devices[endpoint]; ok && d.userID == userID {
		delete(m.devices, endpoint)
	}
	n := 0
	for _, d := range m.devices {
		if d.userID == userID {
			n++
		}
	}
	return n, nil
}

type recordingWatcher struct {
	mu      sync.Mutex
	ensured []string
	dropped []string
}

func (w *recordingWatcher) Ensure(userID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensured = append(w.ensured, userID)
}

func (w *recordingWatcher) Drop(userID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dropped = append(w.dropped, userID)
}

type pushEnv struct {
	devices *memPushDevices
	watcher *recordingWatcher
	enc     *auth.TokenSigner
	// sessions maps a session cookie's token to its user.
	sessions map[string]string
	handler  http.Handler
}

func newPushEnv(t *testing.T, enabled bool) *pushEnv {
	t.Helper()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	e := &pushEnv{
		devices:  &memPushDevices{devices: map[string]pushDevice{}},
		watcher:  &recordingWatcher{},
		enc:      enc,
		sessions: map[string]string{"alice-session": "alice", "bob-session": "bob"},
	}
	cfg := PushConfig{
		Enabled:   enabled,
		PublicKey: "BPublicKey",
		Devices:   e.devices,
		Watcher:   e.watcher,
		CurrentUser: func(ctx context.Context, token string) (auth.User, error) {
			if id, ok := e.sessions[token]; ok {
				return auth.User{ID: id}, nil
			}
			return auth.User{}, auth.ErrUnauthenticated
		},
		Origin: func(host string) string {
			if host == "webmail.internal:8080" {
				return "https://mail.example.com"
			}
			return "https://" + host
		},
	}
	if !enabled {
		cfg.Watcher = nil
	}
	e.handler = RequireAccessToken(enc, AccessCheck{})(NewPushHandlers(cfg))
	return e
}

// do sends a request as userID ("" for none) with the session cookie
// session ("" for none).
func (e *pushEnv) do(t *testing.T, userID, session, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	path := "/api/v1/push/devices"
	if method == http.MethodGet {
		path = "/api/v1/push/key"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "mail.example.org"
	if userID != "" {
		token, err := e.enc.MintAccessToken(auth.AccessTokenClaims{UserID: userID, ExpiresAt: time.Now().Add(time.Minute), SignIn: userID + "@example.org"})
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if session != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: session})
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func subscriptionKeys(t *testing.T) (p256dh, authSecret string) {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	if _, err := rand.Read(a); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(a)
}

const fcmEndpoint = "https://fcm.googleapis.com/fcm/send/abc123"

// deviceBody is a PUT body as a browser's PushSubscription.toJSON() gives it.
func deviceBody(endpoint, p256dh, authSecret string) string {
	return `{"endpoint":"` + endpoint + `","expirationTime":null,"keys":{"p256dh":"` + p256dh + `","auth":"` + authSecret + `"}}`
}

func wantPushError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != code {
		t.Errorf("body = %s, want error %q", rec.Body.String(), code)
	}
}

func TestPushKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		enabled bool
		want    string
	}{
		{true, `{"enabled":true,"publicKey":"BPublicKey"}`},
		{false, `{"enabled":false}`},
	} {
		rec := newPushEnv(t, tc.enabled).do(t, "alice", "", http.MethodGet, "")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tc.want {
			t.Errorf("enabled %v: GET key = %d %s, want 200 %s", tc.enabled, rec.Code, rec.Body.String(), tc.want)
		}
	}
	wantPushError(t, newPushEnv(t, true).do(t, "", "", http.MethodGet, ""), http.StatusUnauthorized, "unauthenticated")
}

func TestPushPutDevice(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t, true)
	p256dh, authSecret := subscriptionKeys(t)
	rec := e.do(t, "alice", "alice-session", http.MethodPut, deviceBody(fcmEndpoint, p256dh, authSecret))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s, want 204", rec.Code, rec.Body.String())
	}
	d := e.devices.devices[fcmEndpoint]
	if d.userID != "alice" || d.sessionID != auth.HashSessionToken("alice-session") || d.origin != "https://mail.example.org" || len(d.p256dh) != 65 || len(d.auth) != 16 {
		t.Errorf("stored device = %+v", d)
	}
	if d.sessionID == "alice-session" {
		t.Error("the session token itself was stored")
	}
	if len(e.watcher.ensured) != 1 || e.watcher.ensured[0] != "alice" {
		t.Errorf("ensured = %v, want [alice]", e.watcher.ensured)
	}

	// The same endpoint from another session (someone else signed in on the
	// browser) moves to it, padded base64 accepted.
	rec = e.do(t, "bob", "bob-session", http.MethodPut, deviceBody(fcmEndpoint, p256dh+"=", authSecret+"=="))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT again = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if d := e.devices.devices[fcmEndpoint]; d.userID != "bob" || d.sessionID != auth.HashSessionToken("bob-session") {
		t.Errorf("moved device = %+v, want bob's session", d)
	}
}

func TestPushPutDeviceOrigin(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t, true)
	p256dh, authSecret := subscriptionKeys(t)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/push/devices", strings.NewReader(deviceBody(fcmEndpoint, p256dh, authSecret)))
	req.Host = "webmail.internal:8080"
	token, err := e.enc.MintAccessToken(auth.AccessTokenClaims{UserID: "alice", ExpiresAt: time.Now().Add(time.Minute), SignIn: "alice@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "alice-session"})
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	if got := e.devices.devices[fcmEndpoint].origin; got != "https://mail.example.com" {
		t.Errorf("origin = %q, want the configured webmail address", got)
	}
}

func TestPushPutDeviceErrors(t *testing.T) {
	t.Parallel()
	p256dh, authSecret := subscriptionKeys(t)
	short := base64.RawURLEncoding.EncodeToString(make([]byte, 64))
	notPoint := base64.RawURLEncoding.EncodeToString(append([]byte{4}, make([]byte, 64)...))
	for _, tc := range []struct {
		name, user, session, body string
		enabled                   bool
		status                    int
		code                      string
	}{
		{"push off", "alice", "alice-session", deviceBody(fcmEndpoint, p256dh, authSecret), false, http.StatusConflict, "push_disabled"},
		{"no access token", "", "alice-session", deviceBody(fcmEndpoint, p256dh, authSecret), true, http.StatusUnauthorized, "unauthenticated"},
		{"no session cookie", "alice", "", deviceBody(fcmEndpoint, p256dh, authSecret), true, http.StatusUnauthorized, "unauthenticated"},
		{"signed-out session", "alice", "old-session", deviceBody(fcmEndpoint, p256dh, authSecret), true, http.StatusUnauthorized, "unauthenticated"},
		{"someone else's session", "alice", "bob-session", deviceBody(fcmEndpoint, p256dh, authSecret), true, http.StatusUnauthorized, "unauthenticated"},
		{"http endpoint", "alice", "alice-session", deviceBody("http://fcm.googleapis.com/fcm/send/x", p256dh, authSecret), true, http.StatusBadRequest, "push_endpoint_refused"},
		{"unknown host", "alice", "alice-session", deviceBody("https://push.example.com/x", p256dh, authSecret), true, http.StatusBadRequest, "push_endpoint_refused"},
		{"no endpoint", "alice", "alice-session", deviceBody("", p256dh, authSecret), true, http.StatusBadRequest, "push_endpoint_refused"},
		{"no keys", "alice", "alice-session", `{"endpoint":"` + fcmEndpoint + `"}`, true, http.StatusBadRequest, "invalid_request"},
		{"short p256dh", "alice", "alice-session", deviceBody(fcmEndpoint, short, authSecret), true, http.StatusBadRequest, "invalid_request"},
		{"p256dh not a point", "alice", "alice-session", deviceBody(fcmEndpoint, notPoint, authSecret), true, http.StatusBadRequest, "invalid_request"},
		{"long auth", "alice", "alice-session", deviceBody(fcmEndpoint, p256dh, authSecret+"AAAA"), true, http.StatusBadRequest, "invalid_request"},
		{"auth not base64", "alice", "alice-session", deviceBody(fcmEndpoint, p256dh, "!!!!!!!!!!!!!!!!!!!!!!"), true, http.StatusBadRequest, "invalid_request"},
		{"malformed JSON", "alice", "alice-session", `{"endpoint":`, true, http.StatusBadRequest, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPushEnv(t, tc.enabled)
			wantPushError(t, e.do(t, tc.user, tc.session, http.MethodPut, tc.body), tc.status, tc.code)
			if len(e.devices.devices) != 0 || len(e.watcher.ensured) != 0 {
				t.Errorf("devices = %v, ensured = %v; want nothing stored", e.devices.devices, e.watcher.ensured)
			}
		})
	}
}

func TestPushPutDeviceStoreFails(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t, true)
	e.devices.fail = true
	p256dh, authSecret := subscriptionKeys(t)
	wantPushError(t, e.do(t, "alice", "alice-session", http.MethodPut, deviceBody(fcmEndpoint, p256dh, authSecret)), http.StatusInternalServerError, "internal_error")
	if len(e.watcher.ensured) != 0 {
		t.Errorf("ensured = %v after a failed save", e.watcher.ensured)
	}
}

func TestPushDeleteDevice(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t, true)
	e.devices.devices[fcmEndpoint] = pushDevice{userID: "alice"}
	e.devices.devices[fcmEndpoint+"2"] = pushDevice{userID: "alice"}
	e.devices.devices[fcmEndpoint+"bob"] = pushDevice{userID: "bob"}

	del := func(user, endpoint string) *httptest.ResponseRecorder {
		return e.do(t, user, "", http.MethodDelete, `{"endpoint":"`+endpoint+`"}`)
	}
	// Someone else's device: 204, untouched.
	if rec := del("alice", fcmEndpoint+"bob"); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE bob's = %d", rec.Code)
	}
	if _, ok := e.devices.devices[fcmEndpoint+"bob"]; !ok {
		t.Error("alice deleted bob's device")
	}
	if rec := del("alice", fcmEndpoint); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d", rec.Code)
	}
	if len(e.watcher.dropped) != 0 {
		t.Errorf("dropped = %v with a device left", e.watcher.dropped)
	}
	if rec := del("alice", fcmEndpoint+"2"); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE last = %d", rec.Code)
	}
	if len(e.watcher.dropped) != 1 || e.watcher.dropped[0] != "alice" {
		t.Errorf("dropped = %v, want [alice] after the last device", e.watcher.dropped)
	}
	// Unknown: still 204.
	if rec := del("alice", "https://fcm.googleapis.com/fcm/send/unknown"); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE unknown = %d, want 204", rec.Code)
	}

	wantPushError(t, e.do(t, "alice", "", http.MethodDelete, `{}`), http.StatusBadRequest, "invalid_request")
	wantPushError(t, e.do(t, "", "", http.MethodDelete, `{"endpoint":"`+fcmEndpoint+`"}`), http.StatusUnauthorized, "unauthenticated")
	e.devices.fail = true
	wantPushError(t, del("alice", fcmEndpoint), http.StatusInternalServerError, "internal_error")
}

func TestPushDeleteDeviceWithPushOff(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t, false)
	e.devices.devices[fcmEndpoint] = pushDevice{userID: "alice"}
	if rec := e.do(t, "alice", "", http.MethodDelete, `{"endpoint":"`+fcmEndpoint+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE with push off = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if len(e.devices.devices) != 0 {
		t.Error("the device stayed")
	}
}
