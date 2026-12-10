package api

import (
	"net/http"
	"slices"
	"testing"
)

// systemAddress reads one of example.org's system addresses.
func (f *mailAdminFixture) systemAddress(kind string) map[string]any {
	f.t.Helper()
	for _, a := range f.list("/api/v1/admin/domains/example.org/system-addresses") {
		if a := a.(map[string]any); a["kind"] == kind {
			return a
		}
	}
	f.t.Fatalf("no %s", kind)
	return nil
}

func (f *mailAdminFixture) wantSystemAddress(kind, state string, deliverTo ...any) {
	f.t.Helper()
	a := f.systemAddress(kind)
	if a["state"] != state || !slices.Equal(a["deliverTo"].([]any), deliverTo) {
		f.t.Errorf("%s = %v %v, want %s %v", kind, a["state"], a["deliverTo"], state, deliverTo)
	}
}

func TestSystemAddresses(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	// The first domain has no mailbox to deliver to yet: it is added without.
	f.expect(http.MethodPost, "/api/v1/admin/domains", map[string]any{"domain": "example.org"}, http.StatusCreated, "")
	f.wantSystemAddress("postmaster", "missing")
	f.expect(http.MethodPost, "/api/v1/admin/system-addresses", nil, http.StatusConflict, "no_mailbox_here")
	for _, a := range []string{"alice", "bob"} {
		f.expect(http.MethodPost, "/api/v1/admin/mailboxes", map[string]any{"address": a + "@example.org", "password": "long enough password"}, http.StatusCreated, "")
	}

	f.expect(http.MethodPost, "/api/v1/admin/system-addresses", nil, http.StatusOK, "")
	f.wantSystemAddress("postmaster", "ready", "alice@example.org")
	f.wantSystemAddress("abuse", "ready", "alice@example.org")
	f.wantSystemAddress("noreply", "ready")
	if a := f.systemAddress("noreply"); a["problem"] != "" {
		t.Errorf("noreply's problem = %v", a["problem"])
	}
	// Doing it again changes nothing.
	f.expect(http.MethodPost, "/api/v1/admin/system-addresses", nil, http.StatusOK, "")

	// None of them is one of the domain's mailboxes or aliases.
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org"); len(got) != 2 {
		t.Errorf("mailboxes = %v", got)
	}
	if got := f.list("/api/v1/admin/aliases?domain=example.org"); len(got) != 0 {
		t.Errorf("aliases = %v", got)
	}
	if got := f.list("/api/v1/admin/domains")[0].(map[string]any)["mailboxes"]; got != float64(2) {
		t.Errorf("mailboxes counted = %v", got)
	}

	f.expectList(http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/abuse", map[string]any{"deliverTo": []string{"bob@example.org"}}, http.StatusOK)
	f.wantSystemAddress("abuse", "ready", "bob@example.org")
	f.wantSystemAddress("postmaster", "ready", "alice@example.org")
	f.expect(http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/abuse", map[string]any{"deliverTo": []string{}}, http.StatusBadRequest, "invalid_request")
	f.expect(http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/noreply", map[string]any{"deliverTo": []string{"bob@example.org"}}, http.StatusNotFound, "not_found")

	// A domain added now has all three at once, and goes with them.
	f.expect(http.MethodPost, "/api/v1/admin/domains", map[string]any{"domain": "example.net"}, http.StatusCreated, "")
	for _, a := range f.list("/api/v1/admin/domains/example.net/system-addresses") {
		if a := a.(map[string]any); a["state"] != "ready" {
			t.Errorf("new domain's %v = %v", a["kind"], a["state"])
		}
	}
	f.expect(http.MethodDelete, "/api/v1/admin/domains/example.net", nil, http.StatusNoContent, "")
}

// A mailbox that has one of the addresses keeps it.
func TestSystemAddressInUse(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect(http.MethodPost, "/api/v1/admin/domains", map[string]any{"domain": "example.org"}, http.StatusCreated, "")
	for _, a := range []string{"alice", "abuse", "noreply"} {
		f.expect(http.MethodPost, "/api/v1/admin/mailboxes", map[string]any{"address": a + "@example.org", "password": "long enough password"}, http.StatusCreated, "")
	}
	f.expect(http.MethodPost, "/api/v1/admin/system-addresses", nil, http.StatusOK, "")
	f.wantSystemAddress("abuse", "in_use", "abuse@example.org")
	f.wantSystemAddress("noreply", "in_use")
	f.wantSystemAddress("postmaster", "ready", "alice@example.org")
	f.expect(http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/abuse", map[string]any{"deliverTo": []string{"alice@example.org"}}, http.StatusConflict, "exists")
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org"); len(got) != 3 {
		t.Errorf("mailboxes = %v", got)
	}
	// An ordinary mailbox at noreply keeps its domain from being removed.
	f.expect(http.MethodDelete, "/api/v1/admin/domains/example.org", nil, http.StatusConflict, "domain_not_empty")
}

// A member the server doesn't have leaves postmaster with its own mailbox.
func TestSystemAddressRefused(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect(http.MethodPost, "/api/v1/admin/domains", map[string]any{"domain": "example.org"}, http.StatusCreated, "")
	got, object, _ := f.do(adminID, http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/postmaster", map[string]any{"deliverTo": []string{"nobody@example.com"}})
	if got < 400 || got >= 500 || object["field"] != "members" {
		t.Errorf("an address elsewhere = %d %v", got, object)
	}
	if account, err := f.h.Server.AccountOf(t.Context(), "postmaster@example.org"); err != nil || account != "postmaster@example.org" {
		t.Errorf("postmaster after the refusal = %q %v", account, err)
	}
}

func (f *mailAdminFixture) expectList(method, path string, body any, status int) {
	f.t.Helper()
	if got, object, _ := f.do(adminID, method, path, body); got != status {
		f.t.Fatalf("%s %s = %d %v, want %d", method, path, got, object, status)
	}
}

// Deleting a mailbox hands what it took over to the administrator, or, when
// that is the one going, leaves it not set up.
func TestSystemAddressesOutliveTheirMailbox(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect(http.MethodPost, "/api/v1/admin/domains", map[string]any{"domain": "example.org"}, http.StatusCreated, "")
	for _, a := range []string{"alice", "bob"} {
		f.expect(http.MethodPost, "/api/v1/admin/mailboxes", map[string]any{"address": a + "@example.org", "password": "long enough password"}, http.StatusCreated, "")
	}
	f.expect(http.MethodPost, "/api/v1/admin/system-addresses", nil, http.StatusOK, "")
	f.expectList(http.MethodPut, "/api/v1/admin/domains/example.org/system-addresses/abuse", map[string]any{"deliverTo": []string{"bob@example.org"}}, http.StatusOK)
	f.expect(http.MethodDelete, "/api/v1/admin/mailboxes/bob@example.org", map[string]any{"confirm": "bob@example.org"}, http.StatusNoContent, "")
	f.wantSystemAddress("abuse", "ready", "alice@example.org")
	// The admin's own mailbox is the only one left to go.
	if err := f.h.Server.LeaveSystemAddresses(t.Context(), "alice@example.org", ""); err != nil {
		t.Fatal(err)
	}
	f.wantSystemAddress("abuse", "missing")
	f.wantSystemAddress("postmaster", "missing")
}
