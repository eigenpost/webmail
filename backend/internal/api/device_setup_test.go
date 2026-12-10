package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/devicesetup"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
)

// deviceProfile stands for a profile, the app password inside.
var deviceProfile = []byte("<plist>" + appPasswordValue + "</plist>")

// fakeDeviceProfiles is the identity service as the device routes see it.
type fakeDeviceProfiles struct {
	fakeAppPasswordService
	unsigned bool
}

func (f *fakeDeviceProfiles) CreateAppPasswordProfile(_ context.Context, userID, accountID, name, scope, fullName, description string) (identity.AppPassword, []byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "profile "+userID+" "+accountID+" "+name+" "+scope+" "+fullName+description)
	if f.err != nil {
		return identity.AppPassword{}, nil, false, f.err
	}
	p := identity.AppPassword{ID: int64(len(f.items) + 1), Name: name, Scope: scope, Created: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	f.items = append(f.items, p)
	return p, bytes.Clone(deviceProfile), !f.unsigned, nil
}

// memoryDeviceLinks keeps links as the Postgres store does.
type memoryDeviceLinks struct {
	mu    sync.Mutex
	links map[string]devicesetup.Link
	// failCreate fails every Create when set.
	failCreate error
}

func (m *memoryDeviceLinks) Create(_ context.Context, hash []byte, l devicesetup.Link) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failCreate != nil {
		return m.failCreate
	}
	if m.links == nil {
		m.links = map[string]devicesetup.Link{}
	}
	m.links[hex.EncodeToString(hash)] = l
	return nil
}

func (m *memoryDeviceLinks) Get(_ context.Context, hash []byte) (devicesetup.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[hex.EncodeToString(hash)]
	if !ok {
		return devicesetup.Link{}, devicesetup.ErrNotFound
	}
	return l, nil
}

func (m *memoryDeviceLinks) MarkDownloaded(_ context.Context, hash []byte, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[hex.EncodeToString(hash)]
	if ok && l.FirstDownloadAt.IsZero() {
		l.FirstDownloadAt = at
		m.links[hex.EncodeToString(hash)] = l
	}
	return nil
}

func (m *memoryDeviceLinks) only(t *testing.T) devicesetup.Link {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.links) != 1 {
		t.Fatalf("links = %d, want 1", len(m.links))
	}
	for _, l := range m.links {
		return l
	}
	return devicesetup.Link{}
}

type deviceSetupRig struct {
	*appPasswordRig
	service *fakeDeviceProfiles
	links   *memoryDeviceLinks
	grants  *fakeGrants
	now     time.Time
	public  http.Handler
}

func newDeviceSetupRig(t *testing.T, account auth.MailAccount) *deviceSetupRig {
	t.Helper()
	rig := &deviceSetupRig{
		service: &fakeDeviceProfiles{},
		links:   &memoryDeviceLinks{},
		grants:  &fakeGrants{},
		now:     time.Date(2026, 12, 10, 9, 0, 0, 500, time.UTC),
	}
	s := DeviceSetup{
		Service: rig.service, Grants: rig.grants, Links: rig.links, Sealer: secretstest.Keyring(t),
		Origin: func(*http.Request) string { return "https://mail.example.com" },
		Now:    func() time.Time { return rig.now },
	}
	rig.appPasswordRig = &appPasswordRig{t: t, handler: NewAppleLinkHandler(s), account: account}
	rig.public = NewDeviceSetupHandler(s)
	return rig
}

// get opens a link as a device does, signed in nowhere.
func (rig *deviceSetupRig) get(url string) *httptest.ResponseRecorder {
	rig.t.Helper()
	rec := httptest.NewRecorder()
	rig.public.ServeHTTP(rec, httptest.NewRequest("GET", strings.TrimPrefix(url, "https://mail.example.com"), nil))
	return rec
}

func (rig *deviceSetupRig) link(name string) map[string]any {
	rig.t.Helper()
	return rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": name, "scope": "both"}, 201, "")
}

func TestAppleLinkMakesAProfileLink(t *testing.T) {
	// Not parallel: it reads the default logger to show the profile never reaches it.
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	rig := newDeviceSetupRig(t, eigenpostAccount())
	rig.expect("POST", "/app-passwords/apple-link", map[string]string{"name": "iPhone", "scope": "both"}, 403, "verification_required")
	for _, tc := range []struct{ name, scope, field string }{
		{"", "mail", "name"},
		{strings.Repeat("x", 65), "mail", "name"},
		{"iPhone", "everything", "scope"},
	} {
		got := rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": tc.name, "scope": tc.scope}, 400, "invalid_request")
		if got["field"] != tc.field {
			t.Errorf("name %q scope %q: field = %v, want %s", tc.name, tc.scope, got["field"], tc.field)
		}
	}

	rec, made := rig.do("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": " iPhone ", "scope": "both"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("apple-link = %d %v", rec.Code, made)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	url, _ := made["url"].(string)
	if !strings.HasPrefix(url, "https://mail.example.com/device-setup/") || len(strings.TrimPrefix(url, "https://mail.example.com/device-setup/")) != 43 {
		t.Errorf("url = %q", url)
	}
	want := map[string]any{
		"id": "1", "name": "iPhone", "scope": "both", "createdAt": "2026-12-10T09:00:00Z", "lastUsedAt": nil, "lastAddress": "",
		"url": url, "expiresAt": "2026-12-10T09:10:00Z", "signed": true,
	}
	if fmt.Sprint(made) != fmt.Sprint(want) {
		t.Errorf("answer = %v\nwant     %v", made, want)
	}
	if got := rig.service.calls; len(got) != 1 || got[0] != "profile user-1 acct-1 iPhone both " {
		t.Errorf("calls = %q", got)
	}
	l := rig.links.only(t)
	if l.UserID != "user-1" || l.AccountID != "acct-1" || l.AppPasswordID != 1 || l.Domain != "example.org" ||
		!l.CreatedAt.Equal(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)) || bytes.Contains(l.ProfileSealed, deviceProfile) {
		t.Errorf("stored %+v", l)
	}
	// The grant is used up.
	rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": "Mac", "scope": "mail"}, 403, "verification_required")

	if got := rig.get(url); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), deviceProfile) {
		t.Errorf("download = %d", got.Code)
	}
	if strings.Contains(logged.String(), appPasswordValue) || strings.Contains(logged.String(), strings.TrimPrefix(url, "https://mail.example.com/device-setup/")) {
		t.Error("the profile or the token reached the log")
	}
}

// The inbox's name goes to the profile trimmed; a bad one makes nothing.
func TestAppleLinkDescription(t *testing.T) {
	rig := newDeviceSetupRig(t, eigenpostAccount())
	body := map[string]string{"grant": "good-grant", "name": "Mac", "scope": "both"}
	for _, bad := range []string{strings.Repeat("x", 65), "a\nb"} {
		body["description"] = bad
		rig.expect("POST", "/app-passwords/apple-link", body, 400, "invalid_request")
	}
	body["description"] = " Acme Invoice "
	rig.expect("POST", "/app-passwords/apple-link", body, 201, "")
	if got := rig.service.calls; len(got) != 1 || !strings.HasSuffix(got[0], " Mac both Acme Invoice") {
		t.Fatalf("calls %q", got)
	}
}

func TestAppleLinkUnsigned(t *testing.T) {
	t.Parallel()
	rig := newDeviceSetupRig(t, eigenpostAccount())
	rig.service.unsigned = true
	if made := rig.link("Mac"); made["signed"] != false {
		t.Errorf("signed = %v, want false", made["signed"])
	}
}

func TestAppleLinkRefusals(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{auth.SignInPassword, auth.SignInGoogle, auth.SignInMicrosoft} {
		account := eigenpostAccount()
		account.SignInKind = kind
		rig := newDeviceSetupRig(t, account)
		rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": "iPhone", "scope": "mail"}, 409, "not_supported")
		if len(rig.service.calls) != 0 {
			t.Errorf("%s: the identity service was asked: %v", kind, rig.service.calls)
		}
	}

	off := newDeviceSetupRig(t, eigenpostAccount())
	off.appPasswordRig.handler = NewAppleLinkHandler(DeviceSetup{Grants: off.grants, Links: off.links})
	off.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": "iPhone", "scope": "mail"}, 409, "reauth_required")

	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"name taken", fmt.Errorf("identity: profile: %w", identity.ErrExists), 409, "exists"},
		{"sign in again", fmt.Errorf("%w: %w", identity.ErrInvalidGrant, identity.ErrInvalidToken), 409, "reauth_required"},
		{"service down", fmt.Errorf("identity: profile: %w", identity.ErrUnavailable), 502, "imap_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newDeviceSetupRig(t, eigenpostAccount())
			rig.service.err = tc.err
			rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": "iPhone", "scope": "mail"}, tc.status, tc.code)
			if rig.grants.used || len(rig.links.links) != 0 {
				t.Errorf("grant used %v, links %d", rig.grants.used, len(rig.links.links))
			}
		})
	}
}

// A link that can't be kept leaves no app password behind, and the grant for another try.
func TestAppleLinkNotKeptRemovesItsAppPassword(t *testing.T) {
	t.Parallel()
	rig := newDeviceSetupRig(t, eigenpostAccount())
	rig.links.failCreate = errors.New("database down")
	rig.expect("POST", "/app-passwords/apple-link", map[string]string{"grant": "good-grant", "name": "iPhone", "scope": "mail"}, 500, "")
	if len(rig.service.items) != 0 || rig.grants.used {
		t.Errorf("app passwords left %v, grant used %v", rig.service.items, rig.grants.used)
	}
	if got := rig.service.calls; len(got) != 2 || got[1] != "remove user-1 acct-1 1" {
		t.Errorf("calls = %q", got)
	}
}

func TestDeviceSetupDownload(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		// first is when the profile was first downloaded, after start; 0 for never.
		first time.Duration
		at    time.Duration
		open  bool
	}{
		{"at once", 0, 0, true},
		{"just before ten minutes", 0, 10*time.Minute - time.Second, true},
		{"at ten minutes", 0, 10 * time.Minute, false},
		{"retry within two minutes", time.Minute, 2*time.Minute + 59*time.Second, true},
		{"two minutes after the first download", time.Minute, 3 * time.Minute, false},
		{"retry, but past ten minutes", 9 * time.Minute, 10 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newDeviceSetupRig(t, eigenpostAccount())
			rig.now = start
			url := rig.link("iPhone")["url"].(string)
			if tc.first > 0 {
				rig.now = start.Add(tc.first)
				if got := rig.get(url); got.Code != 200 {
					t.Fatalf("first download = %d", got.Code)
				}
			}
			rig.now = start.Add(tc.at)
			got := rig.get(url)
			if got.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", got.Header().Get("Cache-Control"))
			}
			if !tc.open {
				if got.Code != 404 || got.Body.String() != calendarSetupGone {
					t.Errorf("= %d %q, want the closed page", got.Code, got.Body.String())
				}
				return
			}
			if got.Code != 200 || !bytes.Equal(got.Body.Bytes(), deviceProfile) {
				t.Fatalf("= %d %q", got.Code, got.Body.String())
			}
			if ct := got.Header().Get("Content-Type"); ct != "application/x-apple-aspen-config" {
				t.Errorf("Content-Type = %q", ct)
			}
			if cd := got.Header().Get("Content-Disposition"); cd != `attachment; filename="example.org.mobileconfig"` {
				t.Errorf("Content-Disposition = %q", cd)
			}
			first := start.Add(tc.first)
			if tc.first == 0 {
				first = start.Add(tc.at)
			}
			if l := rig.links.only(t); !l.FirstDownloadAt.Equal(first) {
				t.Errorf("first download = %v, want %v", l.FirstDownloadAt, first)
			}
		})
	}
}

func TestDeviceSetupBadTokens(t *testing.T) {
	t.Parallel()
	rig := newDeviceSetupRig(t, eigenpostAccount())
	url := rig.link("iPhone")["url"].(string)
	token := strings.TrimPrefix(url, "https://mail.example.com/device-setup/")
	altered := []byte(token)
	altered[0] ^= 1
	if altered[0] == '-' || altered[0] == '_' {
		altered[0] = 'A'
	}
	for _, bad := range []string{
		"not-a-token", string(altered), token[:42], token + "A",
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	} {
		got := rig.get("/device-setup/" + bad)
		if got.Code != 404 || got.Body.String() != calendarSetupGone || got.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("token %q: = %d %q", bad, got.Code, got.Body.String())
		}
	}
	// A profile sealed for another link doesn't open under this one.
	rig.links.mu.Lock()
	for h, l := range rig.links.links {
		l.ProfileSealed = append([]byte(nil), l.ProfileSealed...)
		l.ProfileSealed[len(l.ProfileSealed)-1] ^= 1
		rig.links.links[h] = l
	}
	rig.links.mu.Unlock()
	if got := rig.get(url); got.Code != 404 {
		t.Errorf("altered profile = %d, want 404", got.Code)
	}
}

func TestProfileDomain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ username, host, want string }{
		{"alice@Example.ORG", "mail.example.org", "example.org"},
		{"alice", "mail.example.net", "mail.example.net"},
		{`bob@exa"mple.com`, "x", "example.com"},
		{"bob@", "", "mail"},
	} {
		if got := profileDomain(auth.MailAccount{IMAPUsername: tc.username, IMAPHost: tc.host}); got != tc.want {
			t.Errorf("profileDomain(%q, %q) = %q, want %q", tc.username, tc.host, got, tc.want)
		}
	}
}
