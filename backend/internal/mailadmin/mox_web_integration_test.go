//go:build integration

package mailadmin

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
)

// The admin hosts against a real mox: it takes the handlers as Imapio writes
// them, and the configuration goes back as it was when the test ends.
func TestMoxAdminHosts_Real(t *testing.T) {
	server := moxtest.Real(t)
	m, err := NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var original json.RawMessage
	if err := m.call(ctx, "WebserverConfig", nil, &original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var now json.RawMessage
		if err := m.call(context.Background(), "WebserverConfig", nil, &now); err != nil {
			t.Errorf("read the web server to restore it: %v", err)
			return
		}
		if err := m.call(context.Background(), "WebserverConfigSave", []any{now, original}, nil); err != nil {
			t.Errorf("restore the web server: %v", err)
		}
	})

	// The webmail's handler, as the install writes it.
	var conf map[string]json.RawMessage
	if err := json.Unmarshal(original, &conf); err != nil {
		t.Fatal(err)
	}
	var list []json.RawMessage
	if err := decodeNullable(conf["WebHandlers"], &list); err != nil {
		t.Fatal(err)
	}
	webmail, err := json.Marshal(map[string]any{
		"LogName": "imapio", "Domain": "mail.example.com", "PathRegexp": "^/", "DontRedirectPlainHTTP": false, "Compress": false,
		"WebStatic": nil, "WebRedirect": nil, "WebInternal": nil, "Name": "",
		"WebForward": map[string]any{"StripPath": false, "URL": "http://127.0.0.1:8090/", "ResponseHeaders": map[string]string{"Strict-Transport-Security": "max-age=31536000"}},
		"DNSDomain":  map[string]string{"ASCII": "mail.example.com", "Unicode": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	withWebmail, err := json.Marshal(append(list, webmail))
	if err != nil {
		t.Fatal(err)
	}
	conf["WebHandlers"] = withWebmail
	next, err := json.Marshal(conf)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.call(ctx, "WebserverConfigSave", []any{original, json.RawMessage(next)}, nil); err != nil {
		t.Fatalf("add the webmail's handler: %v", err)
	}

	if err := m.SetAdminHosts(ctx, []string{"admin.example.com", "manage.example.org"}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.AdminHosts(ctx); err != nil || !reflect.DeepEqual(got, []string{"admin.example.com", "manage.example.org"}) {
		t.Fatalf("AdminHosts = %v, %v", got, err)
	}
	var saved struct {
		WebHandlers []struct {
			LogName    string
			Domain     string
			WebForward *struct{ URL string }
		}
	}
	if err := m.call(ctx, "WebserverConfig", nil, &saved); err != nil {
		t.Fatal(err)
	}
	if h := saved.WebHandlers[0]; h.LogName != "imapio-admin-admin.example.com" || h.Domain != "admin.example.com" || h.WebForward == nil || h.WebForward.URL != "http://127.0.0.1:8090/" {
		t.Errorf("first handler = %+v", h)
	}

	if err := m.SetAdminHosts(ctx, []string{"manage.example.org"}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.AdminHosts(ctx); err != nil || !reflect.DeepEqual(got, []string{"manage.example.org"}) {
		t.Fatalf("AdminHosts = %v, %v", got, err)
	}
	if err := m.SetAdminHosts(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := m.AdminHosts(ctx); err != nil || len(got) != 0 {
		t.Fatalf("AdminHosts = %v, %v", got, err)
	}
	if err := m.call(ctx, "WebserverConfig", nil, &saved); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(saved.WebHandlers, func(h struct {
		LogName    string
		Domain     string
		WebForward *struct{ URL string }
	}) bool {
		return h.LogName == "imapio"
	}) {
		t.Error("the webmail's handler went too")
	}
}
