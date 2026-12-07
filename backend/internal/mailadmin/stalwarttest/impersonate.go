package stalwarttest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// CreateImpersonator creates an account that may sign in as any other, as
// `<address>%<its address>` with its own password, the way an administrator
// moves mailboxes off the server, and returns its address and password.
func (s *Server) CreateImpersonator(t *testing.T) (address, password string) {
	t.Helper()
	domains := s.call(t, "x:Domain/query", map[string]any{})
	var query struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(domains, &query); err != nil || len(query.IDs) == 0 {
		t.Fatalf("domains: %s (%v)", domains, err)
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "mover" + hex.EncodeToString(suffix)
	password = "Mover-password-" + hex.EncodeToString(suffix)
	created := s.call(t, "x:Account/set", map[string]any{"create": map[string]any{"a": map[string]any{
		"@type":       "User",
		"name":        name,
		"domainId":    query.IDs[0],
		"roles":       map[string]string{"@type": "User"},
		"permissions": map[string]any{"@type": "Merge", "enabledPermissions": map[string]bool{"impersonate": true}, "disabledPermissions": map[string]bool{}},
		"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": password}},
	}}})
	if !strings.Contains(string(created), `"created"`) {
		t.Fatalf("create impersonator: %s", created)
	}
	return name + "@" + Domain, password
}
