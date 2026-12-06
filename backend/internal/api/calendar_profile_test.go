package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/calendar"
	"github.com/imapio/webmail/backend/internal/calendar/caldavtest"
)

// The profile is signed in by the session cookie; without one, with one that doesn't sign
// in, or for another's account, it is not found.
func TestAppleProfileRoute(t *testing.T) {
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	open := func(ctx context.Context, accountID string) (*calendar.Client, error) {
		return svc.Open(ctx, calendar.Account{ID: accountID, URL: srv.Endpoint(), Username: caldavtest.User, Password: caldavtest.Password, Address: caldavtest.User})
	}
	sessions := func(_ context.Context, token string) (auth.User, error) {
		if token == "alice-session" {
			return auth.User{ID: "alice"}, nil
		}
		return auth.User{}, errors.New("no such session")
	}
	lookup := func(_ context.Context, userID, accountID string) (auth.MailAccount, error) {
		if userID == "alice" && accountID == "acc1" {
			return auth.MailAccount{ID: accountID, OwnerUserID: userID}, nil
		}
		return auth.MailAccount{}, fmt.Errorf("account %s: %w", accountID, auth.ErrMailAccountNotFound)
	}
	h := RequireSessionCookie(sessions)(RequireAccountOwnership(lookup)(NewAppleProfileHandler(open)))
	get := func(account, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+account+"/calendar/apple-profile", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		}
		mux := http.NewServeMux()
		mux.Handle(AppleProfileRoute, h)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	rec := get("acc1", "alice-session")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-apple-aspen-config" ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="calendar.mobileconfig"` ||
		!strings.Contains(rec.Body.String(), "com.apple.caldav.account") {
		t.Fatalf("own account: %d %v\n%s", rec.Code, rec.Header(), rec.Body.String())
	}
	for _, tc := range []struct{ name, account, cookie string }{
		{"no cookie", "acc1", ""},
		{"a cookie that doesn't sign in", "acc1", "stolen"},
		{"another's account", "acc2", "alice-session"},
	} {
		if rec := get(tc.account, tc.cookie); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}
