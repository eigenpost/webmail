package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tink-crypto/tink-go/v2/keyset"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
)

const (
	iPhoneUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	androidUA = "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"
	desktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// phoneSetupFixture is alice with acc1 on a CalDAV server, acc-google managed by Google and
// acc-none with no calendar server; bob owns acc-bob. The clock is set by the test.
type phoneSetupFixture struct {
	setup   CalendarPhoneSetup
	keyring *secrets.Keyring
	now     time.Time
	// owners is who owns each account; a test changes it to take an account away.
	owners map[string]string
}

func newPhoneSetupFixture(t *testing.T) *phoneSetupFixture {
	t.Helper()
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	f := &phoneSetupFixture{
		keyring: secretstest.Keyring(t),
		now:     time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		owners:  map[string]string{"acc1": "alice", "acc-google": "alice", "acc-none": "alice", "acc-bob": "bob"},
	}
	open := func(ctx context.Context, accountID string) (*calendar.Client, error) {
		account, ok := AccountFromContext(ctx)
		if !ok || account.ID != accountID {
			return nil, fmt.Errorf("account %s not resolved", accountID)
		}
		a := calendar.Account{ID: accountID, URL: srv.Endpoint(), Username: caldavtest.User, Password: caldavtest.Password, Address: caldavtest.User,
			PhoneURL: calendar.PhoneURL(srv.Endpoint(), "mail.example.com")}
		switch accountID {
		case "acc-google":
			a.Managed = "google"
		case "acc-none":
			return nil, calendar.ErrNoServer
		}
		return svc.Open(ctx, a)
	}
	lookup := func(_ context.Context, userID, accountID string) (auth.MailAccount, error) {
		if owner, ok := f.owners[accountID]; ok && owner == userID {
			return auth.MailAccount{ID: accountID, OwnerUserID: userID}, nil
		}
		return auth.MailAccount{}, fmt.Errorf("account %s: %w", accountID, auth.ErrMailAccountNotFound)
	}
	f.setup = CalendarPhoneSetup{
		Sealer: f.keyring,
		Open:   open,
		Lookup: lookup,
		Origin: func(*http.Request) string { return "https://mail.example.com" },
		Now:    func() time.Time { return f.now },
	}
	return f
}

// link asks for a phone link to account as user, the way the routes are mounted.
func (f *phoneSetupFixture) link(t *testing.T, user, account string) *httptest.ResponseRecorder {
	t.Helper()
	h := RequireAccountOwnership(f.setup.Lookup)(NewPhoneLinkHandler(f.setup))
	mux := http.NewServeMux()
	mux.Handle(PhoneLinkRoute, h)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+account+"/calendar/phone-link", nil)
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: user}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// token is the token of a link made for user's account.
func (f *phoneSetupFixture) token(t *testing.T, user, account string) string {
	t.Helper()
	rec := f.link(t, user, account)
	if rec.Code != http.StatusOK {
		t.Fatalf("phone link for %s: %d %s", account, rec.Code, rec.Body.String())
	}
	var body struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	token, ok := strings.CutPrefix(body.URL, "https://mail.example.com/calendar-setup/")
	if !ok || token == "" {
		t.Fatalf("link %q", body.URL)
	}
	if want := f.now.Add(15 * time.Minute); !body.ExpiresAt.Equal(want) {
		t.Errorf("expiresAt %v, want %v", body.ExpiresAt, want)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("link Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
	return token
}

// open opens a setup link from a device, with the pages' catch-all mounted beside it as in
// the server, so the route has to win over it.
func (f *phoneSetupFixture) open(token, userAgent string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle(CalendarSetupRoute, NewCalendarSetupHandler(f.setup))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	req := httptest.NewRequest(http.MethodGet, "/calendar-setup/"+token, nil)
	req.Header.Set("User-Agent", userAgent)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func assertSetupGone(t *testing.T, name string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") ||
		rec.Body.String() != calendarSetupGone || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%s: %d %v %q", name, rec.Code, rec.Header(), rec.Body.String())
	}
}

func TestPhoneLinkDevices(t *testing.T) {
	t.Parallel()
	f := newPhoneSetupFixture(t)
	token := f.token(t, "alice", "acc1")

	for _, ua := range []string{iPhoneUA, desktopUA} {
		rec := f.open(token, ua)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-apple-aspen-config" ||
			rec.Header().Get("Content-Disposition") != `attachment; filename="calendar.mobileconfig"` ||
			rec.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(rec.Body.String(), "com.apple.caldav.account") ||
			!strings.Contains(rec.Body.String(), "<string>mail.example.com</string>") {
			t.Errorf("%s: %d %v\n%s", ua, rec.Code, rec.Header(), rec.Body.String())
		}
	}

	rec := f.open(token, androidUA)
	want := "davx5://alice%40example.com@mail.example.com" + caldavtest.Prefix + "/"
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("android: %d %v, want Location %q", rec.Code, rec.Header(), want)
	}
}

func TestPhoneLinkTokenRefused(t *testing.T) {
	t.Parallel()
	f := newPhoneSetupFixture(t)
	token := f.token(t, "alice", "acc1")

	// Opened any number of times until it expires, then never.
	f.now = f.now.Add(15*time.Minute - time.Second)
	if rec := f.open(token, iPhoneUA); rec.Code != http.StatusOK {
		t.Fatalf("a second before expiry: %d", rec.Code)
	}
	f.now = f.now.Add(time.Second)
	assertSetupGone(t, "expired", f.open(token, iPhoneUA))
	f.now = f.now.Add(-15 * time.Minute)

	sealed, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 1
	assertSetupGone(t, "altered", f.open(base64.RawURLEncoding.EncodeToString(sealed), iPhoneUA))
	assertSetupGone(t, "not base64", f.open("not*a*token", iPhoneUA))

	// The same keys sealing a token's fields for something else don't make a token.
	plain, err := json.Marshal(setupToken{Account: "acc1", User: "alice", Expires: f.now.Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.keyring.Seal(plain, auth.IMAPSecretColumn.AD("acc1"))
	if err != nil {
		t.Fatal(err)
	}
	assertSetupGone(t, "sealed for something else", f.open(base64.RawURLEncoding.EncodeToString(other), iPhoneUA))

	// A token naming another's account: as if alice's link were rewritten to bob's.
	forged, err := f.keyring.Seal([]byte(`{"a":"acc-bob","u":"alice","e":`+fmt.Sprint(f.now.Add(time.Hour).Unix())+`}`), calendarSetupAD)
	if err != nil {
		t.Fatal(err)
	}
	assertSetupGone(t, "another's account", f.open(base64.RawURLEncoding.EncodeToString(forged), iPhoneUA))

	// The account leaves alice after the link was made.
	f.owners["acc1"] = "bob"
	assertSetupGone(t, "no longer the user's", f.open(token, androidUA))
}

// A link made before the keys rotate still opens while its key is in the keyring.
func TestPhoneLinkAfterKeyRotation(t *testing.T) {
	t.Parallel()
	f := newPhoneSetupFixture(t)
	token := f.token(t, "alice", "acc1")
	m := keyset.NewManagerFromHandle(f.keyring.Handle())
	if _, err := secrets.AddPrimary(m); err != nil {
		t.Fatal(err)
	}
	h, err := m.Handle()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.keyring.Replace(h); err != nil {
		t.Fatal(err)
	}
	if rec := f.open(token, iPhoneUA); rec.Code != http.StatusOK {
		t.Errorf("after rotation: %d %s", rec.Code, rec.Body.String())
	}
}

// Only an account that offers phone setup gets a link; another's isn't found either.
func TestPhoneLinkNotOffered(t *testing.T) {
	t.Parallel()
	f := newPhoneSetupFixture(t)
	for _, tc := range []struct{ name, user, account string }{
		{"Google keeps the calendars", "alice", "acc-google"},
		{"no calendar server", "alice", "acc-none"},
		{"another's account", "alice", "acc-bob"},
	} {
		rec := f.link(t, tc.user, tc.account)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// A link made while the account offered it doesn't open once it no longer does.
	plain, err := json.Marshal(setupToken{Account: "acc-google", User: "alice", Expires: f.now.Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := f.keyring.Seal(plain, calendarSetupAD)
	if err != nil {
		t.Fatal(err)
	}
	assertSetupGone(t, "no phone setup", f.open(base64.RawURLEncoding.EncodeToString(sealed), iPhoneUA))
}
