package settings

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

const bundledFile = `
bundled:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  admin: "http://mail.example.com:1080/admin/"
  adminPasswordFile: /dev/null
`

// The rules every domain test sends: own and "*" off for adding, Yahoo on.
const domainRules = `"rules":[
	{"match":"own","signIn":true,"addAccount":true},
	{"match":"service:yahoo","signIn":false,"addAccount":true},
	{"match":"example.com","signIn":true,"addAccount":false},
	{"match":"*","signIn":false,"addAccount":false}]`

// A domain's lists are kept with the rules and answered in stored order; a
// list answers every built-in in the rules' order, patterns before "*", a
// built-in left out taking the rules' addAccount.
func TestSettingsAccessDomains(t *testing.T) {
	f := newFixture(t, bundledFile)
	e := f.put("access", `{`+domainRules+`,"domains":[
		{"domain":"Example.NET","signInAt":["https://Mail.example.com/","https://mail.example.com"],"add":[
			{"match":"*","addAccount":true},
			{"match":"alice@example.edu","addAccount":false},
			{"match":"service:yahoo","addAccount":false}]},
		{"domain":"example.org","signInAt":[],"add":null},
		{"domain":"example.edu"}]}`)
	value := asJSON(t, e.Value).(map[string]any)
	got := asJSON(t, value["domains"])
	want := mustJSON(t, `[
		{"domain":"example.net","signInAt":["https://mail.example.com"],"add":[
			{"match":"own","addAccount":true},
			{"match":"service:google","addAccount":true},
			{"match":"service:microsoft","addAccount":true},
			{"match":"service:yahoo","addAccount":false},
			{"match":"service:icloud","addAccount":true},
			{"match":"service:fastmail","addAccount":true},
			{"match":"service:zoho","addAccount":true},
			{"match":"service:aol","addAccount":true},
			{"match":"service:gmx","addAccount":true},
			{"match":"alice@example.edu","addAccount":false},
			{"match":"*","addAccount":true}],"blocklist":[]},
		{"domain":"example.org","signInAt":[],"add":null,"blocklist":[]},
		{"domain":"example.edu","signInAt":[],"add":null,"blocklist":[]}]`)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("domains = %v\nwant %v", got, want)
	}

	// In force, and again after reading the stored value back.
	for _, reopen := range []bool{false, true} {
		if reopen {
			if err := f.store.Reload(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if at := f.cfg.SignInAlsoAt("EXAMPLE.net"); !reflect.DeepEqual(at, []string{"https://mail.example.com"}) {
			t.Errorf("reopen %v: signInAt = %v", reopen, at)
		}
		if add := f.cfg.AddRulesFor("bob@example.net"); len(add) != 11 {
			t.Errorf("reopen %v: example.net's add list = %v", reopen, add)
		}
		if add := f.cfg.AddRulesFor("alice@example.org"); add != nil {
			t.Errorf("reopen %v: example.org has an add list: %v", reopen, add)
		}
		if again := asJSON(t, f.store.All()["access"].Value).(map[string]any)["domains"]; !reflect.DeepEqual(again, want) {
			t.Errorf("reopen %v: GET domains = %v", reopen, again)
		}
	}

	// Without domains, and after DELETE, none: [] on GET.
	for _, step := range []func() Entry{
		func() Entry { return f.put("access", `{`+domainRules+`}`) },
		func() Entry {
			e, err := f.store.Delete(context.Background(), "access")
			if err != nil {
				t.Fatal(err)
			}
			return e
		},
	} {
		e := step()
		if got := asJSON(t, e.Value).(map[string]any)["domains"]; !reflect.DeepEqual(got, []any{}) {
			t.Errorf("domains = %v, want []", got)
		}
		if f.cfg.SignInAlsoAt("example.net") != nil || f.cfg.AddRulesFor("bob@example.net") != nil {
			t.Error("the lists stayed in force")
		}
	}
}

// A domain entry that doesn't pass is refused with its path, and nothing is
// kept.
func TestSettingsAccessDomainsRefused(t *testing.T) {
	f := newFixture(t, bundledFile)
	for _, c := range []struct{ domains, field string }{
		{`[{"domain":"*.example.org"}]`, "domains[0].domain"},
		{`[{"domain":"alice@example.org"}]`, "domains[0].domain"},
		{`[{"domain":""}]`, "domains[0].domain"},
		{`[{"signInAt":[]}]`, "domains[0].domain"},
		{`[{"domain":"example.org"},{"domain":"EXAMPLE.org"}]`, "domains[1].domain"},
		{`[{"domain":"example.org","signInAt":["https://mail.example.com","http://mail.example.com"]}]`, "domains[0].signInAt[1]"},
		{`[{"domain":"example.org","signInAt":["https://mail.example.com/inbox"]}]`, "domains[0].signInAt[0]"},
		{`[{"domain":"example.org","signInAt":["mail.example.com"]}]`, "domains[0].signInAt[0]"},
		{`[{"domain":"example.org","signInAt":["http://localhost"]}]`, "domains[0].signInAt[0]"},
		{`[{"domain":"example.org","add":[{"match":"service:nowhere","addAccount":true}]}]`, "domains[0].add[0]"},
		{`[{"domain":"example.org","add":[{"match":"*","addAccount":true},{"match":"*@*","addAccount":true}]}]`, "domains[0].add[1]"},
		{`[{"domain":"example.org","add":[{"match":"example.com","addAccount":true},{"match":"Example.com","addAccount":false}]}]`, "domains[0].add[1]"},
		{`[{"domain":"example.org","add":[{"match":"example.com"}]}]`, "domains[0].add[0]"},
		{`[{"domain":"example.org","add":[{"match":"example.com","signIn":true,"addAccount":true}]}]`, "domains[0].add[0]"},
		{`[{"domain":"example.org","extra":1}]`, "domains[0]"},
	} {
		_, err := f.store.Put(context.Background(), "access", []byte(`{`+domainRules+`,"domains":`+c.domains+`}`), "user-1")
		var se *config.SettingError
		if !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%s: %v, want field %q", c.domains, err, c.field)
		}
	}
	// "own" needs a bundled server in a domain's list as in the rules.
	plain := newFixture(t, `{}`)
	_, err := plain.store.Put(context.Background(), "access",
		[]byte(`{"rules":[],"domains":[{"domain":"example.org","add":[{"match":"own","addAccount":true}]}]}`), "user-1")
	var se *config.SettingError
	if !errors.As(err, &se) || se.Field != "domains[0].add[0]" {
		t.Errorf("own without a bundled server: %v", err)
	}
	if len(f.rows.rows) != 0 || len(plain.rows.rows) != 0 {
		t.Error("refused values were kept")
	}
}
