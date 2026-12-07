package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/provider"
)

// calendarAccess runs POST .../calendar/access as alice on account.
func (pt *providerTest) calendarAccess(account auth.MailAccount) (*httptest.ResponseRecorder, *http.Cookie) {
	pt.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "https://mail.example.com/api/v1/accounts/"+account.ID+"/calendar/access", nil)
	ctx := withAccountContext(withUserContext(req.Context(), auth.User{ID: "user-alice"}), account)
	rec := httptest.NewRecorder()
	pt.h.CalendarAccess(rec, req.WithContext(ctx))
	for _, c := range rec.Result().Cookies() {
		if c.Name == ProviderFlowCookie {
			return rec, c
		}
	}
	return rec, nil
}

func TestCalendarAccess(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	if rec, _ := pt.calendarAccess(auth.MailAccount{ID: "acct-2", SignInKind: auth.SignInMicrosoft}); rec.Code != http.StatusConflict {
		t.Errorf("microsoft: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := pt.calendarAccess(auth.MailAccount{ID: "acct-3", SignInKind: auth.SignInPassword}); rec.Code != http.StatusConflict {
		t.Errorf("password account: %d %s", rec.Code, rec.Body)
	}

	rec, flow := pt.calendarAccess(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"})
	var body struct {
		URL string `json:"url"`
	}
	if rec.Code != http.StatusOK || flow == nil || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("google: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("include_granted_scopes") != "true" || !provider.HasScope(q.Get("scope"), provider.CalendarScope) || q.Get("prompt") != "consent" || q.Get("login_hint") != "alice@gmail.com" {
		t.Errorf("consent address = %s", u)
	}

	// Back from Google, the grant is replaced with its scopes, and the person lands in the
	// calendar settings.
	var renewed auth.ProviderLogin
	pt.svc.RenewProviderAccountFunc = func(userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error) {
		if userID != "user-alice" || accountID != "acct-1" || switching {
			t.Errorf("renew %s %s %v", userID, accountID, switching)
		}
		renewed = p
		return auth.AccountSummary{ID: accountID}, nil
	}
	pt.endpoint.mu.Lock()
	pt.endpoint.nonce, pt.endpoint.scope = q.Get("nonce"), "openid https://mail.google.com/ "+provider.CalendarScope
	pt.endpoint.mu.Unlock()
	loc, _ := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
	if loc != "/settings/calendar?done=calendar" || !provider.HasScope(renewed.Scopes, provider.CalendarScope) {
		t.Errorf("redirect %q, scopes %q", loc, renewed.Scopes)
	}

	// Declining at Google changes nothing and says so where the person started.
	_, flow = pt.calendarAccess(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"})
	if loc, _ := pt.callback("error=access_denied&state="+url.QueryEscape(stateOf(t, pt, flow)), flow); loc != "/settings/calendar?error=cancelled" {
		t.Errorf("declined: %q", loc)
	}
}

// stateOf reads the state a flow cookie carries.
func stateOf(t *testing.T, pt *providerTest, flow *http.Cookie) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(flow)
	f, ok := pt.h.openFlow(req)
	if !ok {
		t.Fatal("the flow cookie doesn't open")
	}
	return f.State
}
