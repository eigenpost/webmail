package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// oneUser finds only the administrator, by the address they sign in with.
type oneUser struct{ address string }

func (u oneUser) GetUser(_ context.Context, id string) (auth.User, error) {
	if id != adminID {
		return auth.User{}, errors.New("no such user")
	}
	return auth.User{ID: id, SignInAddress: &u.address}, nil
}

// Sign-in lists that would refuse the administrator saving them are refused
// with the list at fault, and nothing is kept; the bundled server's domains
// are allowed as at sign-in.
func TestSettingsSignInLocksYouOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, address, body, field string
	}{
		{"allowed by domain", "alice@example.com", `{"allow":["example.com"],"block":[]}`, ""},
		{"open lists", "alice@example.com", `{"allow":[],"block":["bob@example.com"]}`, ""},
		{"refused by allow", "alice@example.com", `{"allow":["example.org"],"block":[]}`, "allow"},
		{"refused by block", "alice@example.com", `{"allow":[],"block":["Alice@Example.com"]}`, "block"},
		{"refused by both", "alice@example.com", `{"allow":["example.org"],"block":["*.com"]}`, "block"},
		{"bundled domain allowed", "alice@bundled.example.net", `{"allow":["example.org"],"block":[]}`, ""},
		{"bundled domain blocked", "alice@bundled.example.net", `{"allow":["example.org"],"block":["bundled.example.net"]}`, "block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, store, rows := newSettingsStore(t, "")
			handler := NewSettingsAdminHandlers(SettingsAdmin{
				Auth: &mailAdminAuth{}, Settings: store, Activity: &memActivity{},
				Users:   oneUser{address: tc.address},
				Bundled: func(domain string) bool { return domain == "bundled.example.net" },
			})
			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/signIn", strings.NewReader(tc.body))
			req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			_, kept := rows.rows["signIn"]
			if tc.field == "" {
				if rec.Code != http.StatusOK || !kept {
					t.Fatalf("%d %s, kept %v; want 200", rec.Code, rec.Body, kept)
				}
				return
			}
			want := `"error":"signin_locks_you_out","field":"` + tc.field + `"`
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), want) || kept {
				t.Errorf("%d %s, kept %v; want 422 with %s", rec.Code, rec.Body, kept, want)
			}
		})
	}
}
