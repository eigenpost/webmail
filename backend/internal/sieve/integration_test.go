//go:build integration

package sieve

// Integration tests exercising the real Client (scripts.go, client.go)
// against real ManageSieve servers, Dovecot Pigeonhole and mox, started by
// backend/compose.test.yaml, rather than the in-process fake server used by
// scripts_test.go/client_test.go/capabilities_test.go.
//
// The `integration` build tag keeps them out of the default `go test ./...`
// loop. Each server's case skips cleanly rather than failing when its settings
// are unset, so `go test -tags integration ./...` is still safe to run without
// Docker or a live server.
import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// integrationSieveServers runs test once per ManageSieve server of
// backend/compose.test.yaml, each a subtest that skips without that server's
// settings: Dovecot Pigeonhole (EIGENPOST_TEST_SIEVE_*) and mox
// (EIGENPOST_TEST_MOX_*), whose one mailbox is held by one test at a time.
func integrationSieveServers(t *testing.T, test func(t *testing.T, cfg SieveConfig)) {
	t.Run("dovecot", func(t *testing.T) {
		host := os.Getenv("EIGENPOST_TEST_SIEVE_HOST")
		portStr := os.Getenv("EIGENPOST_TEST_SIEVE_PORT")
		user := os.Getenv("EIGENPOST_TEST_SIEVE_USER")
		pass := os.Getenv("EIGENPOST_TEST_SIEVE_PASS")
		if host == "" || portStr == "" || user == "" || pass == "" {
			t.Skip("set EIGENPOST_TEST_SIEVE_HOST/_PORT/_USER/_PASS to run integration tests against a real ManageSieve server (make test-integration sets them, see compose.test.yaml)")
		}
		test(t, integrationSieveConfig(t, host, portStr, user, pass))
	})
	t.Run("mox", func(t *testing.T) {
		portStr := os.Getenv("EIGENPOST_TEST_MOX_SIEVE_PORT")
		user, pass := os.Getenv("EIGENPOST_TEST_MOX_USER"), os.Getenv("EIGENPOST_TEST_MOX_PASS")
		if portStr == "" || user == "" || pass == "" {
			t.Skip("set EIGENPOST_TEST_MOX_SIEVE_PORT, _USER and _PASS to run against mox (make test-integration sets them, see compose.test.yaml)")
		}
		live := moxtest.Real(t)
		test(t, integrationSieveConfig(t, live.Host, portStr, user, pass))
	})
}

// integrationSieveConfig returns a SieveConfig ready to pass to Client
// methods.
func integrationSieveConfig(t *testing.T, host, portStr, user, pass string) SieveConfig {
	t.Helper()
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid ManageSieve port %q: %v", portStr, err)
	}
	return SieveConfig{
		AccountID: "integration-test",
		Host:      host,
		Port:      port,
		// Both test servers' ManageSieve listeners offer no TLS on the test
		// network; TLSModeNone is dev/local-test only, same caveat as the
		// IMAP/SMTP integration suites' TLSModeNone use against
		// Greenmail/Mailpit.
		TLSMode:  imap.TLSModeNone,
		Username: user,
		Secret:   pass,
	}
}

// TestManager_Integration exercises the full upload/list/fetch/activate/
// delete-after-deactivate flow against a
// live Dovecot Pigeonhole server, proving the hand-rolled RFC 5804 client
// interoperates with a real, standard-compliant server rather than
// only the in-process fake.
func TestManager_Integration(t *testing.T) {
	integrationSieveServers(t, testManager)
}

func testManager(t *testing.T, cfg SieveConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client := &Client{}

	name := fmt.Sprintf("eigenpost-integration-%d", time.Now().UnixNano())
	content := "require [\"fileinto\"];\nif header :contains \"subject\" \"spam\" {\n  fileinto \"Junk\";\n}\n"

	// Upload.
	if err := client.PutScript(ctx, cfg, name, content); err != nil {
		t.Fatalf("PutScript() error = %v, want nil (is the server from backend/compose.test.yaml running and reachable at %s:%d?)", err, cfg.Host, cfg.Port)
	}

	// List: the uploaded script should be present and not yet active.
	summaries, err := client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatalf("ListScripts() error = %v, want nil", err)
	}
	found := false
	for _, s := range summaries {
		if s.Name == name {
			found = true
			if s.Active {
				t.Errorf("ListScripts() summary for %q has Active = true, want false (not yet activated)", name)
			}
			break
		}
	}
	if !found {
		t.Fatalf("ListScripts() = %+v, want an entry for %q", summaries, name)
	}

	// Fetch back and compare content.
	script, err := client.GetScript(ctx, cfg, name)
	if err != nil {
		t.Fatalf("GetScript(%q) error = %v, want nil", name, err)
	}
	if script.Content != content {
		t.Errorf("GetScript(%q) Content = %q, want %q", name, script.Content, content)
	}
	if script.Active {
		t.Errorf("GetScript(%q) Active = true, want false (not yet activated)", name)
	}

	// Activate.
	if err := client.SetActive(ctx, cfg, name); err != nil {
		t.Fatalf("SetActive(%q) error = %v, want nil", name, err)
	}

	script, err = client.GetScript(ctx, cfg, name)
	if err != nil {
		t.Fatalf("GetScript(%q) after activate error = %v, want nil", name, err)
	}
	if !script.Active {
		t.Errorf("GetScript(%q) Active = false after SetActive, want true", name)
	}

	// Deleting the active script must be refused by the server per RFC 5804
	// §2.10 (surfaced as ScriptRejected), so deactivate first before
	// deleting.
	if err := client.SetActive(ctx, cfg, ""); err != nil {
		t.Fatalf("SetActive(\"\") (deactivate-all) error = %v, want nil", err)
	}

	if err := client.DeleteScript(ctx, cfg, name); err != nil {
		t.Fatalf("DeleteScript(%q) after deactivate error = %v, want nil", name, err)
	}

	summaries, err = client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatalf("ListScripts() after delete error = %v, want nil", err)
	}
	for _, s := range summaries {
		if s.Name == name {
			t.Errorf("ListScripts() after DeleteScript(%q) still contains it: %+v", name, summaries)
		}
	}
}
