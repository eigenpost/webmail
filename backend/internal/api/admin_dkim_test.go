package api

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// newDKIMFixture adds example.org, which mox makes with two keys named for
// the year, signing with the first. Its checks are held, so only those the
// test seeds count.
func newDKIMFixture(t *testing.T) (*mailAdminFixture, string) {
	t.Helper()
	f := newMailAdminFixture(t)
	release := f.fake.SlowChecks()
	t.Cleanup(release)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	return f, strconv.Itoa(time.Now().Year())
}

// seedDKIMCheck stands in for a finished check of example.org at at, whose
// DKIM verdict names the selectors whose records weren't found.
func (f *mailAdminFixture) seedDKIMCheck(at time.Time, missing ...string) {
	var errs []string
	for _, s := range missing {
		errs = append(errs, "No DKIM DNS record for selector "+strconv.Quote(s)+".")
	}
	f.h.checks.seed("example.org", fetched[[]mailadmin.MoxCheck]{at: at, value: []mailadmin.MoxCheck{
		{Area: "MX"}, {Area: "DKIM", Errors: errs},
	}})
}

// dkimKeys is the answer's keys, each as selector → key.
func (f *mailAdminFixture) dkimKeys(answer map[string]any) map[string]map[string]any {
	f.t.Helper()
	list, ok := answer["keys"].([]any)
	if !ok {
		f.t.Fatalf("keys = %v", answer)
	}
	out := map[string]map[string]any{}
	for _, k := range list {
		key := k.(map[string]any)
		out[key["selector"].(string)] = key
	}
	return out
}

func TestDKIMList(t *testing.T) {
	t.Parallel()
	f, year := newDKIMFixture(t)
	a, b := year+"a", year+"b"

	// Before any check, published is unknown.
	keys := f.dkimKeys(f.expect("GET", "/api/v1/admin/domains/example.org/dkim", nil, 200, ""))
	if len(keys) != 2 || keys[a]["signing"] != true || keys[b]["signing"] != false {
		t.Fatalf("keys = %v", keys)
	}
	for _, s := range []string{a, b} {
		k := keys[s]
		if k["published"] != nil || k["removeAt"] != nil {
			t.Errorf("%s = %v, want published and removeAt null", s, k)
		}
		if record, _ := k["record"].(string); !strings.HasPrefix(record, s+"._domainkey.example.org. TXT \"v=DKIM1;") {
			t.Errorf("%s record = %q", s, record)
		}
	}

	// From the last check: the spare's record wasn't found.
	f.seedDKIMCheck(time.Now(), b)
	keys = f.dkimKeys(f.expect("GET", "/api/v1/admin/domains/example.org/dkim", nil, 200, ""))
	if keys[a]["published"] != true || keys[b]["published"] != false {
		t.Errorf("published = %v, %v", keys[a]["published"], keys[b]["published"])
	}
	if f.fake.Calls("CheckDomain") > 1 {
		t.Errorf("checked %d times", f.fake.Calls("CheckDomain"))
	}

	f.expect("GET", "/api/v1/admin/domains/example.net/dkim", nil, 404, "not_found")
}

func TestDKIMRotate(t *testing.T) {
	t.Parallel()
	f, year := newDKIMFixture(t)
	a, b, c := year+"a", year+"b", year+"c"
	const path = "/api/v1/admin/domains/example.org/dkim"

	// The spare isn't published yet: nothing changes.
	f.seedDKIMCheck(time.Now(), b)
	refused := f.expect("POST", path+"/rotate", nil, 409, "spare_not_published")
	if record, _ := refused["record"].(string); !strings.HasPrefix(record, b+"._domainkey.example.org.") {
		t.Errorf("record = %v", refused["record"])
	}
	if got := f.fake.DKIMSigning("example.org"); !slices.Equal(got, []string{a}) {
		t.Fatalf("signing with %v after a refused rotation", got)
	}

	// Once it is, the spare signs, a new spare is made, and the old key goes
	// in a week.
	f.seedDKIMCheck(time.Now())
	keys := f.dkimKeys(f.expect("POST", path+"/rotate", nil, 200, ""))
	if got := f.fake.DKIMSigning("example.org"); !slices.Equal(got, []string{b}) {
		t.Fatalf("signing with %v", got)
	}
	if len(keys) != 3 || keys[b]["signing"] != true || keys[a]["signing"] != false || keys[c]["signing"] != false {
		t.Fatalf("keys = %v", keys)
	}
	removeAt, err := time.Parse(time.RFC3339, keys[a]["removeAt"].(string))
	if err != nil || removeAt.Sub(time.Now()) < 7*24*time.Hour-time.Minute || removeAt.Sub(time.Now()) > 7*24*time.Hour {
		t.Errorf("old key removeAt = %v (%v)", keys[a]["removeAt"], err)
	}
	// The check predates the new spare, so it hasn't seen its record.
	if keys[c]["published"] != false || keys[c]["removeAt"] != nil || !strings.HasPrefix(keys[c]["record"].(string), c+"._domainkey.") {
		t.Errorf("new spare = %v", keys[c])
	}

	// The key on its way out isn't a spare: the new one must be seen first.
	f.expect("POST", path+"/rotate", nil, 409, "spare_not_published")
	f.later(time.Minute)
	f.seedDKIMCheck(time.Now().Add(time.Minute))
	f.dkimKeys(f.expect("POST", path+"/rotate", nil, 200, ""))
	if got := f.fake.DKIMSigning("example.org"); !slices.Equal(got, []string{c}) {
		t.Fatalf("signing with %v after the second rotation", got)
	}

	var actions []string
	for _, e := range f.activity.entries {
		if strings.HasPrefix(e.Action, "dkim.") {
			if e.Target != "example.org" {
				t.Errorf("%s target %q", e.Action, e.Target)
			}
			actions = append(actions, e.Action)
		}
	}
	if !reflect.DeepEqual(actions, []string{"dkim.rotate", "dkim.rotate"}) {
		t.Errorf("activity = %v", actions)
	}
}

// A domain with one key gets a spare first, and answers as for an
// unpublished one.
func TestDKIMRotateOneKey(t *testing.T) {
	t.Parallel()
	f, year := newDKIMFixture(t)
	a, b := year+"a", year+"b"
	const path = "/api/v1/admin/domains/example.org/dkim"
	f.expect("DELETE", path+"/"+b, nil, 204, "")
	f.seedDKIMCheck(time.Now().Add(-time.Minute))

	// The removed key's name is free again; the new key's own date keeps the
	// earlier check from passing it.
	refused := f.expect("POST", path+"/rotate", nil, 409, "spare_not_published")
	if record, _ := refused["record"].(string); !strings.HasPrefix(record, b+"._domainkey.example.org.") {
		t.Errorf("record = %v, want the new spare's", refused["record"])
	}
	keys := f.dkimKeys(f.expect("GET", path, nil, 200, ""))
	if len(keys) != 2 || keys[a]["signing"] != true || keys[b]["signing"] != false || keys[b]["published"] != false {
		t.Errorf("keys = %v", keys)
	}
	if got := f.fake.DKIMSigning("example.org"); !slices.Equal(got, []string{a}) {
		t.Errorf("signing with %v", got)
	}
}

func TestDKIMRemove(t *testing.T) {
	t.Parallel()
	f, year := newDKIMFixture(t)
	a, b := year+"a", year+"b"
	const path = "/api/v1/admin/domains/example.org/dkim/"

	f.expect("DELETE", path+a, nil, 409, "signing_key")
	f.expect("DELETE", path+year+"z", nil, 404, "not_found")
	f.expect("DELETE", path+b, nil, 204, "")
	keys := f.dkimKeys(f.expect("GET", "/api/v1/admin/domains/example.org/dkim", nil, 200, ""))
	if len(keys) != 1 || keys[a] == nil {
		t.Errorf("keys = %v", keys)
	}
	last := f.activity.entries[len(f.activity.entries)-1]
	if last.Action != "dkim.remove" || last.Target != "example.org" {
		t.Errorf("activity = %+v", last)
	}
}

// The daily job removes the old key once its week is up, and keeps one that
// signs again.
func TestDKIMRetirement(t *testing.T) {
	t.Parallel()
	f, year := newDKIMFixture(t)
	a, b := year+"a", year+"b"
	f.seedDKIMCheck(time.Now())
	f.expect("POST", "/api/v1/admin/domains/example.org/dkim/rotate", nil, 200, "")
	job := DKIMRetirement{Server: f.h.Server, Store: f.h.dkim.store}
	ctx := context.Background()

	if n, err := job.RemoveDueKeys(ctx, time.Now().Add(6*24*time.Hour)); n != 0 || err != nil {
		t.Fatalf("removed %d (%v) before the week was up", n, err)
	}
	if n, err := job.RemoveDueKeys(ctx, time.Now().Add(7*24*time.Hour+time.Minute)); n != 1 || err != nil {
		t.Fatalf("removed %d (%v) after the week", n, err)
	}
	keys := f.dkimKeys(f.expect("GET", "/api/v1/admin/domains/example.org/dkim", nil, 200, ""))
	if keys[a] != nil || keys[b]["signing"] != true || len(keys) != 2 {
		t.Errorf("keys after removal = %v", keys)
	}
	if n, err := job.RemoveDueKeys(ctx, time.Now().Add(30*24*time.Hour)); n != 0 || err != nil {
		t.Errorf("removed %d (%v) again", n, err)
	}

	// A retiring key that signs again is kept, and no longer due.
	f2, _ := newDKIMFixture(t)
	f2.seedDKIMCheck(time.Now())
	f2.expect("POST", "/api/v1/admin/domains/example.org/dkim/rotate", nil, 200, "")
	if err := f2.h.Server.DKIMSign(ctx, "example.org", []string{a}); err != nil {
		t.Fatal(err)
	}
	job2 := DKIMRetirement{Server: f2.h.Server, Store: f2.h.dkim.store}
	if n, err := job2.RemoveDueKeys(ctx, time.Now().Add(8*24*time.Hour)); n != 0 || err != nil {
		t.Errorf("removed %d (%v) of a signing key", n, err)
	}
	if due, _ := f2.h.dkim.store.DueDKIMRemovals(ctx, time.Now().Add(8*24*time.Hour)); len(due) != 0 {
		t.Errorf("still due: %v", due)
	}
}

func TestNextDKIMSelector(t *testing.T) {
	t.Parallel()
	keys := func(names ...string) []mailadmin.MoxDKIMKey {
		var out []mailadmin.MoxDKIMKey
		for _, n := range names {
			out = append(out, mailadmin.MoxDKIMKey{Selector: n})
		}
		return out
	}
	for _, c := range []struct {
		keys []mailadmin.MoxDKIMKey
		want string
	}{
		{nil, "2026a"},
		{keys("2025a", "2025b"), "2026a"},
		{keys("2026a", "2026b"), "2026c"},
		{keys("2026b"), "2026c"},
		{keys("2026z"), "2026aa"},
		{keys("2026az"), "2026ba"},
		{keys("2026a", "mail", "2026x1"), "2026b"},
	} {
		if got := nextDKIMSelector(2026, c.keys); got != c.want {
			t.Errorf("next after %v = %q, want %q", c.keys, got, c.want)
		}
	}
}
