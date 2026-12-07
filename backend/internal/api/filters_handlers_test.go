package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

const filtersPath = "/api/v1/accounts/acct1/filters"

// filtersEnv serves the filters routes over a memSieve, with Trash named by
// trash (an error when trashErr is set).
type filtersEnv struct {
	m        *memSieve
	resolve  SieveConfigResolver
	trash    string
	trashErr error
	imapErr  error
	leases   int
}

func newFiltersEnv() *filtersEnv {
	m := newMemSieve()
	m.ext = sieve.Extensions{"fileinto", "mailbox", "imap4flags", "copy", "vacation"}
	return &filtersEnv{m: m, resolve: fixedSieveConfigResolver(testAccountSieveConfig), trash: "Papierkorb"}
}

func (e *filtersEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	resolveIMAP := func(_ context.Context, _ string) (imap.Engine, error) {
		if e.imapErr != nil {
			return nil, e.imapErr
		}
		e.leases++
		return &fakeEngine{ResolveSpecialFolderFunc: func(kind imap.SpecialFolder) (string, error) {
			if kind != imap.SpecialFolderTrash {
				t.Errorf("resolved %q, want Trash", kind)
			}
			return e.trash, e.trashErr
		}}, nil
	}
	handler := NewFiltersHandlers(e.m, e.resolve, resolveIMAP)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(withAccountContext(withUserContext(req.Context(), auth.User{ID: "user1"}), auth.MailAccount{ID: "acct1"}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

type filtersBodyJSON struct {
	Rules      []sieve.Rule `json:"rules"`
	Extensions struct {
		Mailbox    bool `json:"mailbox"`
		IMAP4Flags bool `json:"imap4flags"`
		Copy       bool `json:"copy"`
	} `json:"extensions"`
	Active      bool    `json:"active"`
	OtherActive *string `json:"otherActive"`
}

func decodeFilters(t *testing.T, rec *httptest.ResponseRecorder) filtersBodyJSON {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	for _, key := range []string{"rules", "extensions", "active", "otherActive"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("body %s has no %q", rec.Body.String(), key)
		}
	}
	if string(raw["rules"]) == "null" {
		t.Fatalf("rules is null, want a list: %s", rec.Body.String())
	}
	var got filtersBodyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return got
}

var newsRule = sieve.Rule{ID: "r1", Name: "News", On: true, Match: sieve.MatchAll,
	Conditions: []sieve.Condition{{Field: sieve.FieldFrom, Op: sieve.OpContains, Value: "news@example.com"}},
	Actions:    []sieve.Action{{Type: sieve.ActionMove, Folder: "News"}, {Type: sieve.ActionRead}}}

func rulesJSON(t *testing.T, rules ...sieve.Rule) string {
	t.Helper()
	if rules == nil {
		rules = []sieve.Rule{}
	}
	b, err := json.Marshal(map[string]any{"rules": rules})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGetFilters(t *testing.T) {
	t.Parallel()
	saved := func(t *testing.T, rules ...sieve.Rule) string {
		t.Helper()
		block, err := sieve.RulesBlock(rules, sieve.Extensions{"fileinto", "imap4flags"}, "")
		if err != nil {
			t.Fatal(err)
		}
		return sieve.InsertRules("", block, nil)
	}
	tests := []struct {
		name      string
		setup     func(t *testing.T, e *filtersEnv)
		wantRules []sieve.Rule
		active    bool
		other     string
	}{
		{name: "no scripts", setup: func(*testing.T, *filtersEnv) {}, wantRules: []sieve.Rule{}},
		{name: "Eigenpost's script active", setup: func(t *testing.T, e *filtersEnv) {
			e.m.scripts["imapio"], e.m.active = saved(t, newsRule), "imapio"
		}, wantRules: []sieve.Rule{newsRule}, active: true},
		{name: "another script active", setup: func(t *testing.T, e *filtersEnv) {
			e.m.scripts["imapio"], e.m.scripts["mine"], e.m.active = saved(t, newsRule), "keep;\r\n", "mine"
		}, wantRules: []sieve.Rule{newsRule}, other: "mine"},
		{name: "a header broken by hand", setup: func(t *testing.T, e *filtersEnv) {
			e.m.scripts["imapio"], e.m.active = strings.Replace(saved(t, newsRule), `{"v":1`, `{"v":`, 1), "imapio"
		}, wantRules: []sieve.Rule{}, active: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFiltersEnv()
			e.m.ext = sieve.Extensions{"fileinto", "imap4flags", "copy"}
			tt.setup(t, e)
			got := decodeFilters(t, e.do(t, http.MethodGet, filtersPath, ""))
			if !slices.EqualFunc(got.Rules, tt.wantRules, rulesEqual) {
				t.Fatalf("rules = %+v, want %+v", got.Rules, tt.wantRules)
			}
			if got.Active != tt.active || (got.OtherActive == nil) != (tt.other == "") || (got.OtherActive != nil && *got.OtherActive != tt.other) {
				t.Fatalf("active %v, otherActive %v; want %v, %q", got.Active, got.OtherActive, tt.active, tt.other)
			}
			if got.Extensions.Mailbox || !got.Extensions.IMAP4Flags || !got.Extensions.Copy {
				t.Fatalf("extensions = %+v", got.Extensions)
			}
			if len(e.m.calls) != 0 {
				t.Fatalf("GET wrote: %v", e.m.calls)
			}
		})
	}
}

func rulesEqual(a, b sieve.Rule) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

func TestPutFilters_Saves(t *testing.T) {
	t.Parallel()
	autoReply, err := sieve.AutoReplyBlock(sieve.AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	const before, after = "# mine\r\nrequire [\"fileinto\"];\r\n", "if header :contains \"subject\" \"x\" { fileinto \"X\"; }\r\n"

	t.Run("no scripts: created and activated", func(t *testing.T) {
		e := newFiltersEnv()
		got := decodeFilters(t, e.do(t, http.MethodPut, filtersPath, rulesJSON(t, newsRule)))
		if !got.Active || got.OtherActive != nil || len(got.Rules) != 1 || !rulesEqual(got.Rules[0], newsRule) {
			t.Fatalf("body = %+v", got)
		}
		if want := []string{"put imapio", "activate imapio"}; !slices.Equal(e.m.calls, want) {
			t.Fatalf("calls = %v, want %v", e.m.calls, want)
		}
		script := e.m.scripts["imapio"]
		for _, want := range []string{
			`require ["fileinto", "mailbox", "imap4flags"]; # imapio:require` + "\r\n",
			`  fileinto :create "News";` + "\r\n",
			`  addflag "\\Seen";` + "\r\n",
		} {
			if !strings.Contains(script, want) {
				t.Fatalf("script has no %q:\n%s", want, script)
			}
		}
		if e.leases != 0 {
			t.Fatalf("no delete, but Trash was resolved")
		}
	})

	t.Run("the auto-reply and outside text stay byte for byte", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["imapio"], e.m.active = before+autoReply+after, "imapio"
		decodeFilters(t, e.do(t, http.MethodPut, filtersPath, rulesJSON(t, newsRule)))
		first := e.m.scripts["imapio"]
		decodeFilters(t, e.do(t, http.MethodPut, filtersPath, rulesJSON(t)))
		second := e.m.scripts["imapio"]

		block, err := sieve.RulesBlock([]sieve.Rule{newsRule}, e.m.ext, "")
		if err != nil {
			t.Fatal(err)
		}
		want := `require ["fileinto", "mailbox", "imap4flags"]; # imapio:require` + "\r\n" + before + autoReply + block + after
		if first != want {
			t.Fatalf("script =\n%q\nwant\n%q", first, want)
		}
		empty, err := sieve.RulesBlock(nil, e.m.ext, "")
		if err != nil {
			t.Fatal(err)
		}
		if want := before + autoReply + empty + after; second != want {
			t.Fatalf("emptied =\n%q\nwant\n%q", second, want)
		}
		if want := []string{"put imapio", "put imapio"}; !slices.Equal(e.m.calls, want) {
			t.Fatalf("calls = %v, want %v (already active)", e.m.calls, want)
		}
		if a, ok := sieve.ParseAutoReply(second); !ok || !a.On {
			t.Fatalf("auto-reply lost: %+v %v", a, ok)
		}
	})

	t.Run("another script active: saved, not activated", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["mine"], e.m.active = "keep;\r\n", "mine"
		got := decodeFilters(t, e.do(t, http.MethodPut, filtersPath, rulesJSON(t, newsRule)))
		if got.Active || got.OtherActive == nil || *got.OtherActive != "mine" {
			t.Fatalf("active %v, otherActive %v", got.Active, got.OtherActive)
		}
		if want := []string{"put imapio"}; !slices.Equal(e.m.calls, want) || e.m.active != "mine" || e.m.scripts["mine"] != "keep;\r\n" {
			t.Fatalf("calls = %v, active %q, mine %q", e.m.calls, e.m.active, e.m.scripts["mine"])
		}
	})

	t.Run("delete files into the account's Trash", func(t *testing.T) {
		e := newFiltersEnv()
		rule := newsRule
		rule.Actions = []sieve.Action{{Type: sieve.ActionDelete}}
		decodeFilters(t, e.do(t, http.MethodPut, filtersPath, rulesJSON(t, rule)))
		if !strings.Contains(e.m.scripts["imapio"], `  fileinto "Papierkorb";`+"\r\n") || e.leases != 1 {
			t.Fatalf("leases %d, script:\n%s", e.leases, e.m.scripts["imapio"])
		}
	})
}

func TestPutFilters_Errors(t *testing.T) {
	t.Parallel()
	deleteRule := newsRule
	deleteRule.Actions = []sieve.Action{{Type: sieve.ActionDelete}}
	badRule := newsRule
	badRule.Conditions = nil
	tests := []struct {
		name       string
		body       string
		setup      func(e *filtersEnv)
		wantStatus int
		wantCode   string
	}{
		{name: "malformed JSON", body: `{"rules":`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "no rules", body: `{}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "a rule over the limits", body: rulesJSON(t, badRule), wantStatus: 400, wantCode: "invalid_request"},
		{name: "read without imap4flags", body: rulesJSON(t, newsRule), setup: func(e *filtersEnv) { e.m.ext = sieve.Extensions{"fileinto"} }, wantStatus: 409, wantCode: "filter_action_unavailable"},
		{name: "move without fileinto", body: rulesJSON(t, newsRule), setup: func(e *filtersEnv) { e.m.ext = sieve.Extensions{"imap4flags"} }, wantStatus: 409, wantCode: "filter_action_unavailable"},
		{name: "delete with no Trash", body: rulesJSON(t, deleteRule), setup: func(e *filtersEnv) {
			e.trashErr = &imap.ErrUnsupported{Capability: "special-use:\\Trash"}
		}, wantStatus: 409, wantCode: "filter_action_unavailable"},
		{name: "delete, IMAP down", body: rulesJSON(t, deleteRule), setup: func(e *filtersEnv) {
			e.imapErr = &imap.ErrUnavailable{Err: errors.New("dial: refused")}
		}, wantStatus: 502, wantCode: "imap_unavailable"},
		{name: "not configured", body: rulesJSON(t, newsRule), setup: func(e *filtersEnv) { e.resolve = notConfiguredResolver }, wantStatus: 404, wantCode: "sieve_not_configured"},
		{name: "no ManageSieve", body: rulesJSON(t, newsRule), setup: func(e *filtersEnv) {
			e.m.extErr = &sieve.ErrUnsupported{Capability: "ManageSieve"}
		}, wantStatus: 404, wantCode: "unsupported_extension"},
		{name: "script rejected", body: rulesJSON(t, newsRule), setup: func(e *filtersEnv) {
			e.m.putErr = map[string]error{"imapio": &sieve.ScriptRejected{Name: "imapio", Reason: "line 3: unknown extension"}}
		}, wantStatus: 422, wantCode: "script_rejected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFiltersEnv()
			if tt.setup != nil {
				tt.setup(e)
			}
			rec := e.do(t, http.MethodPut, filtersPath, tt.body)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeBody(t, rec); got["error"] != tt.wantCode {
				t.Fatalf("body = %v, want %s", got, tt.wantCode)
			}
			if e.m.active != "" {
				t.Fatalf("a failed save activated %q", e.m.active)
			}
			if tt.wantStatus != 422 && len(e.m.calls) != 0 {
				t.Fatalf("a refused save wrote: %v", e.m.calls)
			}
			assertNoServerName(t, rec.Body.String())
		})
	}

	t.Run("the server's reason is shown", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.putErr = map[string]error{"imapio": &sieve.ScriptRejected{Name: "imapio", Reason: "line 3: unknown extension"}}
		rec := e.do(t, http.MethodPut, filtersPath, rulesJSON(t, newsRule))
		if got := decodeBody(t, rec); !strings.Contains(got["message"].(string), "line 3: unknown extension") {
			t.Fatalf("message = %v", got["message"])
		}
	})
}

func TestActivateFilters(t *testing.T) {
	t.Parallel()
	autoReply, err := sieve.AutoReplyBlock(sieve.AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "")
	if err != nil {
		t.Fatal(err)
	}
	rulesBlock, err := sieve.RulesBlock([]sieve.Rule{newsRule}, sieve.Extensions{"fileinto", "imap4flags"}, "")
	if err != nil {
		t.Fatal(err)
	}
	imapio := sieve.InsertRules("", rulesBlock, []string{"fileinto", "imap4flags"})

	t.Run("another active: the auto-reply moves along", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["imapio"], e.m.scripts["mine"], e.m.active = imapio, "require \"fileinto\";\r\n"+autoReply+"keep;\r\n", "mine"
		got := decodeFilters(t, e.do(t, http.MethodPost, filtersPath+"/activate", ""))
		if !got.Active || got.OtherActive != nil || len(got.Rules) != 1 {
			t.Fatalf("body = %+v", got)
		}
		if e.m.active != "imapio" {
			t.Fatalf("active = %q", e.m.active)
		}
		if a, ok := sieve.ParseAutoReply(e.m.scripts["imapio"]); !ok || !a.On {
			t.Fatalf("auto-reply not moved:\n%s", e.m.scripts["imapio"])
		}
		if e.m.scripts["mine"] != "require \"fileinto\";\r\nkeep;\r\n" {
			t.Fatalf("mine = %q", e.m.scripts["mine"])
		}
		if rules, ok := sieve.ReadRules(e.m.scripts["imapio"]); !ok || len(rules) != 1 {
			t.Fatalf("rules lost:\n%s", e.m.scripts["imapio"])
		}
	})

	t.Run("no script of Eigenpost's yet: an empty one", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["mine"], e.m.active = "keep;\r\n", "mine"
		got := decodeFilters(t, e.do(t, http.MethodPost, filtersPath+"/activate", ""))
		if !got.Active || len(got.Rules) != 0 || e.m.active != "imapio" {
			t.Fatalf("body = %+v, active %q", got, e.m.active)
		}
		if rules, ok := sieve.ReadRules(e.m.scripts["imapio"]); !ok || len(rules) != 0 {
			t.Fatalf("imapio = %q", e.m.scripts["imapio"])
		}
	})

	t.Run("already active: nothing written", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["imapio"], e.m.active = imapio, "imapio"
		got := decodeFilters(t, e.do(t, http.MethodPost, filtersPath+"/activate", ""))
		if !got.Active || len(e.m.calls) != 0 {
			t.Fatalf("body = %+v, calls %v", got, e.m.calls)
		}
	})

	t.Run("refused", func(t *testing.T) {
		e := newFiltersEnv()
		e.m.scripts["imapio"], e.m.scripts["mine"], e.m.active = imapio, "keep;\r\n", "mine"
		e.m.activeErr = &sieve.ScriptRejected{Name: "imapio", Reason: "no"}
		rec := e.do(t, http.MethodPost, filtersPath+"/activate", "")
		if rec.Code != http.StatusUnprocessableEntity || e.m.active != "mine" {
			t.Fatalf("status %d, active %q", rec.Code, e.m.active)
		}
	})
}

func TestListScripts_MarksEigenpost(t *testing.T) {
	t.Parallel()
	m := newMemSieve()
	m.scripts["imapio"], m.scripts["mine"], m.active = "", "keep;", "mine"
	rec := doSieveRequest(t, NewSieveHandlers(m, fixedSieveConfigResolver(testAccountSieveConfig)), http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", nil)
	var got struct {
		Scripts []map[string]any `json:"scripts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	want := []map[string]any{
		{"name": "imapio", "active": false, "imapio": true},
		{"name": "mine", "active": true, "imapio": false},
	}
	if len(got.Scripts) != len(want) {
		t.Fatalf("scripts = %v", got.Scripts)
	}
	for i := range want {
		for k, v := range want[i] {
			if got.Scripts[i][k] != v {
				t.Fatalf("scripts[%d] = %v, want %v", i, got.Scripts[i], want[i])
			}
		}
	}
}
