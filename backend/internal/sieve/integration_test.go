//go:build integration

package sieve

// Integration test suite for tasks-sieve.md G023, exercising the real
// Client implementation (scripts.go, client.go) against a real ManageSieve
// server (Dovecot Pigeonhole, started via backend/docker-compose.test.yml)
// rather than the in-process fake server harness used by
// scripts_test.go/client_test.go/capabilities_test.go.
//
// This file is guarded by the `integration` build tag (mirroring
// backend/internal/smtp/integration_test.go's and
// backend/internal/imap/integration_test.go's pattern; see quickstart.md
// Sieve Amendment §9's `-tags integration` invocation) so it is excluded
// from the default `go test ./...` loop: running it requires a live Dovecot
// Pigeonhole container reachable at IMAPIO_TEST_SIEVE_HOST/_PORT with
// IMAPIO_TEST_SIEVE_USER/_PASS credentials, which is not available in every
// dev/CI environment. The test skips cleanly (via integrationSieveConfig's
// t.Skip) rather than failing when those env vars are unset, so
// `go test -tags integration ./...` is still safe to run without Docker/a
// live server present — it just skips.
import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// integrationSieveConfig reads the IMAPIO_TEST_SIEVE_* env vars documented
// in quickstart.md Sieve Amendment §9 and returns a SieveConfig ready to
// pass to Client methods. It skips the calling test (rather than failing)
// when the required env vars aren't set, matching
// backend/internal/smtp/integration_test.go's integrationSMTPConfig
// pattern.
func integrationSieveConfig(t *testing.T) SieveConfig {
	t.Helper()

	host := os.Getenv("IMAPIO_TEST_SIEVE_HOST")
	portStr := os.Getenv("IMAPIO_TEST_SIEVE_PORT")
	user := os.Getenv("IMAPIO_TEST_SIEVE_USER")
	pass := os.Getenv("IMAPIO_TEST_SIEVE_PASS")

	if host == "" || portStr == "" || user == "" || pass == "" {
		t.Skip("set IMAPIO_TEST_SIEVE_HOST/_PORT/_USER/_PASS to run integration tests against a real ManageSieve server (see quickstart.md Sieve Amendment §9)")
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid IMAPIO_TEST_SIEVE_PORT %q: %v", portStr, err)
	}

	return SieveConfig{
		AccountID: "integration-test",
		Host:      host,
		Port:      port,
		// Dovecot Pigeonhole's ManageSieve listener (container-internal
		// 4190, mapped to host 4190 in docker-compose.test.yml) offers no
		// TLS/STARTTLS in the disposable test config; TLSModeNone is
		// dev/local-test only, same caveat as the IMAP/SMTP integration
		// suites' TLSModeNone use against Greenmail/Mailpit.
		TLSMode:  imap.TLSModeNone,
		Username: user,
		Secret:   pass,
	}
}

// TestManager_Integration exercises the full upload/list/fetch/activate/
// delete-after-deactivate flow (quickstart.md Sieve Amendment §9) against a
// live Dovecot Pigeonhole server, proving the hand-rolled RFC 5804 client
// interoperates with a real, standard-compliant server (SC-003) rather than
// only the in-process fake.
func TestManager_Integration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg := integrationSieveConfig(t)
	client := &Client{}

	name := fmt.Sprintf("imapio-integration-%d", time.Now().UnixNano())
	content := "require [\"fileinto\"];\nif header :contains \"subject\" \"spam\" {\n  fileinto \"Junk\";\n}\n"

	// Upload.
	if err := client.PutScript(ctx, cfg, name, content); err != nil {
		t.Fatalf("PutScript() error = %v, want nil (is the dovecot-pigeonhole container from backend/docker-compose.test.yml running and reachable at %s:%d?)", err, cfg.Host, cfg.Port)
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
