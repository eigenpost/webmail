package mailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The bodies below are the server's answers as captured from Stalwart 0.16.14.
const (
	unauthorized  = `{"type":"about:blank","status":401,"title":"Unauthorized","detail":"You have to authenticate first."}`
	wrongCurrent  = `{"methodResponses":[["x:AccountPassword/set",{"accountId":"c","notUpdated":{"singleton":{"type":"forbidden","description":"Current secret is incorrect."}}},"c1"]],"sessionState":"1a53c251"}`
	tooShort      = `{"methodResponses":[["x:AccountPassword/set",{"accountId":"c","notUpdated":{"singleton":{"type":"invalidProperties","description":"Password must be at least 8 characters long.","properties":["secret"]}}},"c1"]],"sessionState":"1a53c251"}`
	changed       = `{"methodResponses":[["x:AccountPassword/set",{"accountId":"c","updated":{"singleton":null}},"c1"]],"sessionState":"1a53c251"}`
	noPowerKey    = `{"methodResponses":[["error",{"type":"forbidden","description":"You are not authorized to update objects of this type"},"c1"]],"sessionState":"1"}`
	noPowerPerson = `{"methodResponses":[["error",{"type":"forbidden","description":"You are not authorized to create, update or destroy objects of this type"},"c1"]],"sessionState":"1"}`
	power         = `{"methodResponses":[["x:Account/set",{"accountId":"d","notUpdated":{"zzzzzzzz":{"type":"notFound"}}},"c1"]],"sessionState":"1"}`
)

func server(t *testing.T, status int, body string) (string, *http.Request) {
	t.Helper()
	seen := &http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = *r.Clone(context.Background())
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		seen.Body = io.NopCloser(strings.NewReader(string(data)))
		w.WriteHeader(status)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("write answer: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, seen
}

func TestChangePasswordAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		check  func(error) bool
	}{
		{"changed", 200, changed, func(err error) bool { return err == nil }},
		{"password refused at the door", 401, unauthorized, func(err error) bool { return errors.Is(err, ErrWrongPassword) }},
		{"wrong current password", 200, wrongCurrent, func(err error) bool { return errors.Is(err, ErrWrongPassword) }},
		{"new password refused", 200, tooShort, func(err error) bool {
			var rejected *ErrRejected
			return errors.As(err, &rejected) && rejected.Reason == "Password must be at least 8 characters long."
		}},
		{"server failing", 503, "", isUnavailable},
		{"a redirect is not followed", 302, "", isUnavailable},
		{"not JMAP", 200, "<html>", isUnavailable},
		{"no answer inside", 200, `{"methodResponses":[]}`, isUnavailable},
		{"neither updated nor refused", 200, `{"methodResponses":[["x:AccountPassword/set",{},"c1"]]}`, isUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := server(t, tc.status, tc.body)
			err := NewStalwart(url).ChangePassword(context.Background(), "alice@example.com", "old", "new")
			if !tc.check(err) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func isUnavailable(err error) bool {
	var unavailable *ErrUnavailable
	return errors.As(err, &unavailable)
}

func TestChangePasswordSendsTheCall(t *testing.T) {
	url, seen := server(t, 200, changed)
	if err := NewStalwart(url).ChangePassword(context.Background(), "alice@example.com", "old-pass", "new-pass"); err != nil {
		t.Fatal(err)
	}
	user, pass, ok := seen.BasicAuth()
	if !ok || user != "alice@example.com" || pass != "old-pass" {
		t.Fatalf("signed in as %q / %q", user, pass)
	}
	var body struct {
		MethodCalls [][]json.RawMessage `json:"methodCalls"`
	}
	if err := json.NewDecoder(seen.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	var params struct {
		Update map[string]struct {
			Secret        string `json:"secret"`
			CurrentSecret string `json:"currentSecret"`
		} `json:"update"`
	}
	if err := json.Unmarshal(body.MethodCalls[0][1], &params); err != nil {
		t.Fatal(err)
	}
	if got := params.Update["singleton"]; got.Secret != "new-pass" || got.CurrentSecret != "old-pass" {
		t.Fatalf("params: %+v", got)
	}
}

func TestRedirectKeepsTheCredential(t *testing.T) {
	var followed bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	t.Cleanup(target.Close)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(first.Close)
	if err := NewStalwart(first.URL).ChangePassword(context.Background(), "alice@example.com", "old", "new"); !isUnavailable(err) {
		t.Fatalf("got %v", err)
	}
	if followed {
		t.Fatal("the redirect was followed")
	}
}

func TestHasAccountPower(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		want      bool
		wantError bool
	}{
		{name: "limited key", status: 200, body: noPowerKey},
		{name: "ordinary person", status: 200, body: noPowerPerson},
		{name: "administrator or a key with update", status: 200, body: power, want: true},
		{name: "signing in refused counts as power", status: 401, body: unauthorized, want: true},
		{name: "any other refusal counts as power", status: 200, body: `{"methodResponses":[["error",{"type":"serverFail"},"c1"]]}`, want: true},
		{name: "server failing is no answer", status: 503, wantError: true},
		{name: "garbage is no answer", status: 200, body: "<html>", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := server(t, tc.status, tc.body)
			got, err := NewStalwart(url).HasAccountPower(context.Background(), APIKey("key"))
			if tc.wantError != isUnavailable(err) || (!tc.wantError && err != nil) {
				t.Fatalf("error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestCreateMailboxAnswers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  string
		check func(error) bool
	}{
		{"created", `{"methodResponses":[["x:Account/set",{"created":{"a":{"id":"e"}}},"c1"]]}`, func(err error) bool { return err == nil }},
		{"taken", `{"methodResponses":[["x:Account/set",{"notCreated":{"a":{"type":"primaryKeyViolation","properties":["email"],"objectId":{"object":"Account","id":"d"}}}},"c1"]]}`,
			func(err error) bool { return errors.Is(err, ErrAddressTaken) }},
		{"weak password", `{"methodResponses":[["x:Account/set",{"notCreated":{"a":{"type":"invalidProperties","description":"Password is too weak.","properties":["secret"]}}},"c1"]]}`,
			func(err error) bool {
				var rejected *ErrRejected
				return errors.As(err, &rejected) && rejected.Reason == "Password is too weak."
			}},
		{"key may not", noPowerKey, func(err error) bool { return errors.Is(err, ErrForbidden) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := server(t, 200, tc.body)
			if err := NewStalwart(url).CreateMailbox(context.Background(), APIKey("k"), "carol", "b", "Carol-pass-1"); !tc.check(err) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestLookups(t *testing.T) {
	url, _ := server(t, 200, `{"methodResponses":[["x:Domain/query",{"ids":["b"]},"c1"]]}`)
	if id, err := NewStalwart(url).DomainID(context.Background(), APIKey("k"), "example.com"); err != nil || id != "b" {
		t.Fatalf("domain: %q %v", id, err)
	}
	url, _ = server(t, 200, `{"methodResponses":[["x:Account/query",{"ids":[]},"c1"]]}`)
	if exists, err := NewStalwart(url).AccountExists(context.Background(), APIKey("k"), "carol", "b"); err != nil || exists {
		t.Fatalf("account: %v %v", exists, err)
	}
	url, _ = server(t, 401, unauthorized)
	if _, err := NewStalwart(url).DomainID(context.Background(), APIKey("k"), "example.com"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("refused key: %v", err)
	}
}
