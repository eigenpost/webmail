package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/auth"
)

// bundledYAML names a bundled server, so "own" is a rule.
const bundledYAML = `
bundled:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  admin: "http://mail.example.com:1080/admin/"
  adminPasswordFile: /dev/null
`

type accessRig struct {
	handler http.Handler
	rows    *memSettingRows
	act     *memActivity
}

func newAccessRig(t *testing.T, yaml, admin string) accessRig {
	t.Helper()
	cfg, store, rows := newSettingsStore(t, yaml)
	act := &memActivity{}
	bundled := func(domain string) bool { return domain == "example.org" }
	return accessRig{rows: rows, act: act, handler: NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: store, Activity: act,
		Users:  oneUser{address: admin},
		Access: &access.Evaluator{Config: cfg, Bundled: bundled},
	})}
}

func (r accessRig) do(t *testing.T, method, body string) (int, map[string]any) {
	t.Helper()
	path := "/api/v1/admin/settings/access"
	if method == http.MethodGet {
		path = "/api/v1/admin/settings"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v in %s", method, err, rec.Body)
	}
	return rec.Code, out
}

// matches is the rules' match values, in order.
func matches(t *testing.T, entry any) []string {
	t.Helper()
	value := entry.(map[string]any)["value"].(map[string]any)
	var out []string
	for _, r := range value["rules"].([]any) {
		out = append(out, r.(map[string]any)["match"].(string))
	}
	return out
}

const services = "service:google,service:microsoft,service:yahoo,service:icloud,service:fastmail,service:zoho,service:aol,service:gmx"

// GET answers the rules in their order, built-in ones filled in; read from
// the lists without stored rules, with their source. PUT keeps them, DELETE
// goes back to the lists.
func TestSettingsAccessRoundTrip(t *testing.T) {
	t.Parallel()
	r := newAccessRig(t, bundledYAML+"signin: {allow: [\"example.com\"]}\n", "alice@example.org")
	_, all := r.do(t, http.MethodGet, "")
	entry := all["access"].(map[string]any)
	if got := strings.Join(matches(t, entry), ","); got != "own,"+services+",example.com,*" || entry["source"] != "file" || entry["fileSet"] != true {
		t.Errorf("older values: %s, source %v, fileSet %v", got, entry["source"], entry["fileSet"])
	}

	code, out := r.do(t, http.MethodPut, `{"rules":[
		{"match":"*","signIn":false,"addAccount":false},
		{"match":"Example.NET","signIn":true,"addAccount":true},
		{"match":"service:google","signIn":false,"addAccount":true},
		{"match":"bob@example.org","signIn":false,"addAccount":false}
	]}`)
	if code != http.StatusOK || out["source"] != "dashboard" {
		t.Fatalf("PUT: %d %v", code, out)
	}
	if got := strings.Join(matches(t, out), ","); got != "own,"+services+",example.net,bob@example.org,*" {
		t.Errorf("PUT answered %s", got)
	}
	if _, kept := r.rows.rows["access"]; !kept || len(r.act.entries) != 1 || r.act.entries[0].Action != "settings.access" {
		t.Errorf("kept %v, activity %+v", kept, r.act.entries)
	}

	code, out = r.do(t, http.MethodDelete, "")
	if code != http.StatusOK || out["source"] != "file" || strings.Join(matches(t, out), ",") != "own,"+services+",example.com,*" {
		t.Errorf("DELETE: %d %v", code, out)
	}
}

// Rules that don't pass are refused with the rule at fault, and nothing is
// kept.
func TestSettingsAccessRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, yaml, body, field string
	}{
		{"pattern doesn't parse", bundledYAML, `{"rules":[{"match":"own","signIn":true,"addAccount":true},{"match":"a@b@c","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"unknown service", bundledYAML, `{"rules":[{"match":"service:hotmail","signIn":true,"addAccount":true}]}`, "rules[0]"},
		{"own without a bundled server", ``, `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"own","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"everyone as a pattern", bundledYAML, `{"rules":[{"match":"*@*","signIn":true,"addAccount":true}]}`, "rules[0]"},
		{"given twice", bundledYAML, `{"rules":[{"match":"example.com","signIn":true,"addAccount":true},{"match":"Example.COM","signIn":false,"addAccount":true}]}`, "rules[1]"},
		{"built-in given twice", bundledYAML, `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"*","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"a use left out", bundledYAML, `{"rules":[{"match":"example.com","signIn":true}]}`, "rules[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAccessRig(t, tc.yaml, "alice@example.com")
			code, out := r.do(t, http.MethodPut, tc.body)
			if _, kept := r.rows.rows["access"]; code != http.StatusBadRequest || out["error"] != "invalid_request" || out["field"] != tc.field || kept {
				t.Errorf("%d %v, kept %v; want 400 with %s", code, out, kept, tc.field)
			}
		})
	}
}

// Rules that would refuse sign-in to the administrator saving them are
// refused with the rule that decides, and nothing is kept.
func TestSettingsAccessLocksYouOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, admin, body, field string
	}{
		{"allowed by own", "alice@example.org", `{"rules":[{"match":"*","signIn":false,"addAccount":false}]}`, ""},
		{"refused by everything else", "alice@example.com", `{"rules":[{"match":"example.net","signIn":true,"addAccount":true},{"match":"*","signIn":false,"addAccount":false}]}`, "rules[1]"},
		{"refused by own", "alice@example.org", `{"rules":[{"match":"own","signIn":false,"addAccount":true}]}`, "rules[0]"},
		{"own refused beside it", "alice@example.org", `{"rules":[{"match":"own","signIn":true,"addAccount":true},{"match":"*","signIn":true,"addAccount":true},{"match":"example.org","signIn":false,"addAccount":true}]}`, "rules[2]"},
		{"refused by an address", "alice@example.org", `{"rules":[{"match":"alice@example.org","signIn":false,"addAccount":false}]}`, "rules[0]"},
		{"the address beats its domain", "alice@example.com", `{"rules":[{"match":"example.com","signIn":false,"addAccount":false},{"match":"alice@example.com","signIn":true,"addAccount":true}]}`, ""},
		{"a service", "alice@gmail.com", `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"service:google","signIn":false,"addAccount":true}]}`, "rules[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAccessRig(t, bundledYAML, tc.admin)
			code, out := r.do(t, http.MethodPut, tc.body)
			_, kept := r.rows.rows["access"]
			if tc.field == "" {
				if code != http.StatusOK || !kept {
					t.Errorf("%d %v, kept %v; want 200", code, out, kept)
				}
				return
			}
			if code != http.StatusUnprocessableEntity || out["error"] != "signin_locks_you_out" || out["field"] != tc.field || kept {
				t.Errorf("%d %v, kept %v; want 422 with %s", code, out, kept, tc.field)
			}
		})
	}
}
