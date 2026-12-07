// Package stalwarttest gives integration tests accounts on the real Stalwart in
// backend/compose.test.yaml. Tests skip without it.
package stalwarttest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

const (
	// Domain is the one domain the test server has.
	Domain = "example.com"
	// IMAPPort is plain IMAP, set up by docker/stalwart/start.sh.
	IMAPPort = 143
	// SubmissionPort is plain SMTP submission, set up by the same script.
	SubmissionPort = 587
)

// Server is the running Stalwart.
type Server struct {
	Host     string
	JMAPURL  string
	Admin    string // the administrator's address
	AdminKey string // the administrator's password
}

// Start returns the test server, skipping the test if there is none.
func Start(t *testing.T) *Server {
	t.Helper()
	host, file := os.Getenv("EIGENPOST_TEST_STALWART_HOST"), os.Getenv("EIGENPOST_TEST_STALWART_ADMIN_FILE")
	if host == "" || file == "" {
		t.Skip("EIGENPOST_TEST_STALWART_HOST and EIGENPOST_TEST_STALWART_ADMIN_FILE not set")
	}
	secret, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read administrator password: %v", err)
	}
	return &Server{
		Host:     host,
		JMAPURL:  "http://" + host + ":8080/jmap/",
		Admin:    "admin@" + Domain,
		AdminKey: strings.TrimSpace(string(secret)),
	}
}

// CreateUser creates an ordinary mailbox with a name no other test uses, and
// returns its address.
func (s *Server) CreateUser(t *testing.T, password string) string {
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
	name := "user" + hex.EncodeToString(suffix)
	created := s.call(t, "x:Account/set", map[string]any{"create": map[string]any{"a": map[string]any{
		"@type":       "User",
		"name":        name,
		"domainId":    query.IDs[0],
		"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": password}},
	}}})
	var answer struct {
		Created map[string]json.RawMessage `json:"created"`
	}
	if err := json.Unmarshal(created, &answer); err != nil || answer.Created["a"] == nil {
		t.Fatalf("create user: %s (%v)", created, err)
	}
	return name + "@" + Domain
}

// SignsIn reports whether the server accepts the password.
func (s *Server) SignsIn(t *testing.T, address, password string) bool {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, strings.TrimSuffix(s.JMAPURL, "/jmap/")+"/jmap/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(address, password)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatalf("session: %v", err)
	}
	return res.StatusCode == http.StatusOK
}

func (s *Server) call(t *testing.T, method string, params any) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"using":       []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"},
		"methodCalls": []any{[]any{method, params, "c1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, s.JMAPURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(s.Admin, s.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	data, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var answer struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || len(answer.MethodResponses) != 1 || len(answer.MethodResponses[0]) < 2 {
		t.Fatal(fmt.Errorf("%s: %d %s (%v)", method, res.StatusCode, data, err))
	}
	return answer.MethodResponses[0][1]
}

// CreateKey creates a non-administrator account holding permissions, and an
// API key on it that inherits them, as an operator would for Eigenpost.
func (s *Server) CreateKey(t *testing.T, permissions ...string) string {
	t.Helper()
	_, key := s.CreateKeyAccount(t, permissions...)
	return key
}

// CreateKeyAccount is CreateKey, also returning the account's address.
func (s *Server) CreateKeyAccount(t *testing.T, permissions ...string) (address, key string) {
	t.Helper()
	domains := s.call(t, "x:Domain/query", map[string]any{})
	var query struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(domains, &query); err != nil || len(query.IDs) == 0 {
		t.Fatalf("domains: %s (%v)", domains, err)
	}
	enabled := map[string]bool{}
	for _, p := range permissions {
		enabled[p] = true
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name, password := "service"+hex.EncodeToString(suffix), "Service-password-"+hex.EncodeToString(suffix)
	created := s.call(t, "x:Account/set", map[string]any{"create": map[string]any{"a": map[string]any{
		"@type":       "User",
		"name":        name,
		"domainId":    query.IDs[0],
		"roles":       map[string]string{"@type": "User"},
		"permissions": map[string]any{"@type": "Merge", "enabledPermissions": enabled, "disabledPermissions": map[string]bool{}},
		"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": password}},
	}}})
	if !strings.Contains(string(created), `"created"`) {
		t.Fatalf("create service account: %s", created)
	}
	owner := &Server{Host: s.Host, JMAPURL: s.JMAPURL, Admin: name + "@" + Domain, AdminKey: password}
	answer := owner.call(t, "x:ApiKey/set", map[string]any{"create": map[string]any{"k": map[string]string{"description": "test"}}})
	var made struct {
		Created map[string]struct {
			Secret string `json:"secret"`
		} `json:"created"`
	}
	if err := json.Unmarshal(answer, &made); err != nil || made.Created["k"].Secret == "" {
		t.Fatalf("create key: %s (%v)", answer, err)
	}
	return name + "@" + Domain, made.Created["k"].Secret
}
