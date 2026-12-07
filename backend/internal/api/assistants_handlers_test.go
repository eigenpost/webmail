package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// memAssistantStore keeps the connection and activity rows the assistant
// routes reach, with the store contract's behaviour: everything scoped to its
// user, oldest first, another person's account or connection refused. The
// embedded interface is never set: a method these routes don't reach panics.
type memAssistantStore struct {
	auth.AssistantStore

	mu          sync.Mutex
	owners      map[string]string // account ID -> user ID
	connections []auth.AssistantConnection
	activity    []auth.AssistantActivity
	nextID      int
	now         time.Time
}

func newMemAssistantStore(owners map[string]string) *memAssistantStore {
	return &memAssistantStore{owners: owners, now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
}

func (m *memAssistantStore) find(userID, id string) int {
	return slices.IndexFunc(m.connections, func(c auth.AssistantConnection) bool { return c.ID == id && c.UserID == userID })
}

func (m *memAssistantStore) CreateAssistantConnection(ctx context.Context, c auth.AssistantConnection, secretHash []byte) (auth.AssistantConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range c.AccountIDs {
		if m.owners[id] != c.UserID {
			return auth.AssistantConnection{}, auth.ErrInvalidAssistantAccounts
		}
	}
	m.nextID++
	m.now = m.now.Add(time.Minute)
	c.ID = fmt.Sprintf("00000000-0000-4000-8000-%012d", m.nextID)
	c.CreatedAt = m.now
	c.AccountIDs = slices.Clone(c.AccountIDs)
	m.connections = append(m.connections, c)
	return c, nil
}

func (m *memAssistantStore) ListAssistantConnections(ctx context.Context, userID string) ([]auth.AssistantConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []auth.AssistantConnection
	for _, c := range m.connections {
		if c.UserID == userID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memAssistantStore) GetAssistantConnection(ctx context.Context, userID, id string) (auth.AssistantConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(userID, id)
	if i < 0 {
		return auth.AssistantConnection{}, auth.ErrAssistantNotFound
	}
	return m.connections[i], nil
}

func (m *memAssistantStore) UpdateAssistantConnection(ctx context.Context, userID, id string, change auth.AssistantChange) (auth.AssistantConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(userID, id)
	if i < 0 {
		return auth.AssistantConnection{}, auth.ErrAssistantNotFound
	}
	c := m.connections[i]
	if c.Revoked() && (change.Permission != nil && *change.Permission != c.Permission ||
		change.AccountIDs != nil && !slices.Equal(*change.AccountIDs, c.AccountIDs)) {
		return auth.AssistantConnection{}, auth.ErrAssistantRevoked
	}
	if change.AccountIDs != nil {
		for _, a := range *change.AccountIDs {
			if m.owners[a] != userID {
				return auth.AssistantConnection{}, auth.ErrInvalidAssistantAccounts
			}
		}
		c.AccountIDs = slices.Clone(*change.AccountIDs)
	}
	if change.Name != nil {
		c.Name = *change.Name
	}
	if change.Permission != nil {
		c.Permission = *change.Permission
	}
	m.connections[i] = c
	return c, nil
}

func (m *memAssistantStore) RevokeAssistantConnection(ctx context.Context, userID, id string, at time.Time) (auth.AssistantConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(userID, id)
	if i < 0 {
		return auth.AssistantConnection{}, auth.ErrAssistantNotFound
	}
	if m.connections[i].RevokedAt == nil {
		at = at.UTC()
		m.connections[i].RevokedAt = &at
	}
	return m.connections[i], nil
}

func (m *memAssistantStore) DeleteAssistantConnection(ctx context.Context, userID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(userID, id)
	if i < 0 {
		return auth.ErrAssistantNotFound
	}
	m.connections = slices.Delete(m.connections, i, i+1)
	return nil
}

func (m *memAssistantStore) AppendAssistantActivity(ctx context.Context, e auth.AssistantActivity) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = int64(len(m.activity) + 1)
	m.activity = append(m.activity, e)
	return nil
}

func (m *memAssistantStore) ListAssistantActivity(ctx context.Context, userID, id string, before int64, limit int) ([]auth.AssistantActivity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.find(userID, id) < 0 {
		return nil, auth.ErrAssistantNotFound
	}
	var out []auth.AssistantActivity
	for _, e := range slices.Backward(m.activity) {
		if e.ConnectionID == id && (before == 0 || e.ID < before) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

// memAssistantPeople is the stored Users and their accounts.
type memAssistantPeople struct {
	users    map[string]auth.User
	accounts map[string][]auth.AccountSummary
}

func (p memAssistantPeople) GetUser(ctx context.Context, userID string) (auth.User, error) {
	u, ok := p.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	return u, nil
}

func (p memAssistantPeople) ListAccounts(ctx context.Context, userID string) ([]auth.AccountSummary, error) {
	return p.accounts[userID], nil
}

const (
	aliceID      = "10000000-0000-4000-8000-000000000001"
	bobID        = "10000000-0000-4000-8000-000000000002"
	alicePrimary = "20000000-0000-4000-8000-000000000001"
	aliceOther   = "20000000-0000-4000-8000-000000000002"
	bobPrimary   = "20000000-0000-4000-8000-000000000003"
)

// The service main.go passes is what the routes need.
var _ AssistantPeople = auth.Service(nil)

var assistantSecretShape = regexp.MustCompile(`^imapio_ac_[A-Za-z0-9_-]{43}$`)

type assistantFixture struct {
	handler http.Handler
	store   *memAssistantStore
	off     map[string]bool // sign-in addresses the operator turned off
}

func newAssistantFixture(t *testing.T) *assistantFixture {
	t.Helper()
	aliceAddress, bobAddress := "alice@example.com", "bob@example.net"
	people := memAssistantPeople{
		users: map[string]auth.User{
			aliceID: {ID: aliceID, PrimaryAccountID: alicePrimary, SignInAddress: &aliceAddress},
			bobID:   {ID: bobID, PrimaryAccountID: bobPrimary, SignInAddress: &bobAddress},
		},
		accounts: map[string][]auth.AccountSummary{
			aliceID: {
				{ID: alicePrimary, IMAPUsername: "alice", IsPrimary: true},
				{ID: aliceOther, IMAPUsername: "alice@example.org"},
			},
			bobID: {{ID: bobPrimary, IMAPUsername: "bob@example.net", IsPrimary: true}},
		},
	}
	store := newMemAssistantStore(map[string]string{alicePrimary: aliceID, aliceOther: aliceID, bobPrimary: bobID})
	f := &assistantFixture{store: store, off: map[string]bool{}}
	allowed := func(address string) bool { return !f.off[address] }
	f.handler = NewAssistantHandlers(auth.NewAssistants(store), people, allowed, func(*http.Request) string { return "https://mail.example.com/" })
	return f
}

func (f *assistantFixture) do(t *testing.T, userID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if userID != "" {
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// create makes a connection for alice and returns its ID.
func (f *assistantFixture) create(t *testing.T, name string) string {
	t.Helper()
	rec := f.do(t, aliceID, http.MethodPost, "/api/v1/assistants",
		`{"name":"`+name+`","permission":"read","accountIds":["`+alicePrimary+`"]}`)
	wantStatus(t, rec, http.StatusCreated)
	var out struct {
		Connection assistantConnectionJSON `json:"connection"`
	}
	decodeAssistant(t, rec, &out)
	return out.Connection.ID
}

func decodeAssistant(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
}

func wantAssistantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	wantStatus(t, rec, status)
	var body map[string]any
	decodeAssistant(t, rec, &body)
	if body["error"] != code {
		t.Fatalf("error = %v, want %q (body %s)", body["error"], code, rec.Body.String())
	}
	return body
}

func TestAssistants_CreateThenList(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)

	rec := f.do(t, aliceID, http.MethodPost, "/api/v1/assistants",
		`{"name":"  Claude  ","permission":"read","accountIds":["`+alicePrimary+`"]}`)
	wantStatus(t, rec, http.StatusCreated)
	var created struct {
		Connection map[string]any `json:"connection"`
		Secret     string         `json:"secret"`
	}
	decodeAssistant(t, rec, &created)
	if !assistantSecretShape.MatchString(created.Secret) {
		t.Errorf("secret = %q, want the connection secret shape", created.Secret)
	}
	c := created.Connection
	if c["name"] != "Claude" || c["permission"] != "read" || c["origin"] != "secret" {
		t.Errorf("connection = %v, want name Claude, permission read, origin secret", c)
	}
	if c["lastUsedAt"] != nil || c["revokedAt"] != nil {
		t.Errorf("lastUsedAt, revokedAt = %v, %v, want null", c["lastUsedAt"], c["revokedAt"])
	}
	for _, key := range []string{"lastUsedAt", "revokedAt"} {
		if _, ok := c[key]; !ok {
			t.Errorf("connection has no %s, want it present as null", key)
		}
	}
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(c["createdAt"])); err != nil {
		t.Errorf("createdAt %v is not RFC 3339: %v", c["createdAt"], err)
	}
	// The primary account is named by the sign-in address, not its bare username.
	wantAccounts := []any{map[string]any{"id": alicePrimary, "address": "alice@example.com"}}
	if fmt.Sprint(c["accounts"]) != fmt.Sprint(wantAccounts) {
		t.Errorf("accounts = %v, want %v", c["accounts"], wantAccounts)
	}

	rec = f.do(t, aliceID, http.MethodGet, "/api/v1/assistants", "")
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), `"secret":`) || strings.Contains(rec.Body.String(), created.Secret) {
		t.Errorf("list carries the secret: %s", rec.Body.String())
	}
	var list struct {
		Address     string           `json:"address"`
		Connections []map[string]any `json:"connections"`
	}
	decodeAssistant(t, rec, &list)
	if list.Address != "https://mail.example.com/mcp" {
		t.Errorf("address = %q, want https://mail.example.com/mcp", list.Address)
	}
	if len(list.Connections) != 1 || list.Connections[0]["id"] != c["id"] || list.Connections[0]["name"] != "Claude" {
		t.Errorf("connections = %v, want the one just made", list.Connections)
	}

	// Another person sees none of it.
	rec = f.do(t, bobID, http.MethodGet, "/api/v1/assistants", "")
	wantStatus(t, rec, http.StatusOK)
	decodeAssistant(t, rec, &list)
	if len(list.Connections) != 0 {
		t.Errorf("bob's connections = %v, want none", list.Connections)
	}
}

func TestAssistants_ListNewestFirst(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	first, second, third := f.create(t, "One"), f.create(t, "Two"), f.create(t, "Three")

	rec := f.do(t, aliceID, http.MethodGet, "/api/v1/assistants", "")
	wantStatus(t, rec, http.StatusOK)
	var list struct {
		Connections []assistantConnectionJSON `json:"connections"`
	}
	decodeAssistant(t, rec, &list)
	var got []string
	for _, c := range list.Connections {
		got = append(got, c.ID)
	}
	if want := []string{third, second, first}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want newest first %v", got, want)
	}
}

func TestAssistants_EmptyList(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	rec := f.do(t, aliceID, http.MethodGet, "/api/v1/assistants", "")
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"connections":[]`) {
		t.Errorf("body = %s, want connections as an empty array", rec.Body.String())
	}
}

func TestAssistants_Validation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		body  string
		code  string
		field string
	}{
		{"blank name", `{"name":"   ","permission":"read","accountIds":["` + alicePrimary + `"]}`, "invalid_name", "name"},
		{"missing name", `{"permission":"read","accountIds":["` + alicePrimary + `"]}`, "invalid_name", "name"},
		{"81-character name", `{"name":"` + strings.Repeat("n", 81) + `","permission":"read","accountIds":["` + alicePrimary + `"]}`, "invalid_name", "name"},
		{"unknown permission", `{"name":"Claude","permission":"send","accountIds":["` + alicePrimary + `"]}`, "invalid_permission", "permission"},
		{"missing permission", `{"name":"Claude","accountIds":["` + alicePrimary + `"]}`, "invalid_permission", "permission"},
		{"no accounts", `{"name":"Claude","permission":"read","accountIds":[]}`, "invalid_accounts", "accountIds"},
		{"missing accounts", `{"name":"Claude","permission":"read"}`, "invalid_accounts", "accountIds"},
		{"someone else's account", `{"name":"Claude","permission":"read","accountIds":["` + bobPrimary + `"]}`, "invalid_accounts", "accountIds"},
		{"own and someone else's account", `{"name":"Claude","permission":"draft","accountIds":["` + alicePrimary + `","` + bobPrimary + `"]}`, "invalid_accounts", "accountIds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAssistantFixture(t)
			body := wantAssistantError(t, f.do(t, aliceID, http.MethodPost, "/api/v1/assistants", tt.body), http.StatusBadRequest, tt.code)
			if body["field"] != tt.field {
				t.Errorf("field = %v, want %q", body["field"], tt.field)
			}
			if _, has := body["message"]; !has {
				t.Error("error body has no message")
			}
			cs, err := f.store.ListAssistantConnections(context.Background(), aliceID)
			if err != nil || len(cs) != 0 {
				t.Errorf("after a refused create: %v, %v; want nothing stored", cs, err)
			}
		})
	}

	t.Run("80-character name", func(t *testing.T) {
		f := newAssistantFixture(t)
		rec := f.do(t, aliceID, http.MethodPost, "/api/v1/assistants",
			`{"name":"`+strings.Repeat("ä", 80)+`","permission":"draft","accountIds":["`+alicePrimary+`","`+aliceOther+`"]}`)
		wantStatus(t, rec, http.StatusCreated)
	})
	t.Run("malformed body", func(t *testing.T) {
		f := newAssistantFixture(t)
		wantAssistantError(t, f.do(t, aliceID, http.MethodPost, "/api/v1/assistants", `{"name":`), http.StatusBadRequest, "invalid_request")
	})

	patches := []struct {
		name  string
		body  string
		code  string
		field string
	}{
		{"blank name", `{"name":" "}`, "invalid_name", "name"},
		{"unknown permission", `{"permission":"admin"}`, "invalid_permission", "permission"},
		{"no accounts", `{"accountIds":[]}`, "invalid_accounts", "accountIds"},
		{"someone else's account", `{"accountIds":["` + bobPrimary + `"]}`, "invalid_accounts", "accountIds"},
	}
	for _, tt := range patches {
		t.Run("PATCH "+tt.name, func(t *testing.T) {
			f := newAssistantFixture(t)
			id := f.create(t, "Claude")
			body := wantAssistantError(t, f.do(t, aliceID, http.MethodPatch, "/api/v1/assistants/"+id, tt.body), http.StatusBadRequest, tt.code)
			if body["field"] != tt.field {
				t.Errorf("field = %v, want %q", body["field"], tt.field)
			}
		})
	}
}

func TestAssistants_UpdateRevokeDelete(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	id := f.create(t, "Claude")
	path := "/api/v1/assistants/" + id

	rec := f.do(t, aliceID, http.MethodPatch, path,
		`{"name":" Helper ","permission":"draft","accountIds":["`+aliceOther+`","`+alicePrimary+`"]}`)
	wantStatus(t, rec, http.StatusOK)
	var c assistantConnectionJSON
	decodeAssistant(t, rec, &c)
	if c.Name != "Helper" || c.Permission != "draft" {
		t.Errorf("updated = %+v, want Helper, draft", c)
	}
	// Granted accounts come back sorted by ID, each named by its address.
	wantAccounts := []assistantAccountJSON{{ID: alicePrimary, Address: "alice@example.com"}, {ID: aliceOther, Address: "alice@example.org"}}
	if !slices.Equal(c.Accounts, wantAccounts) {
		t.Errorf("accounts = %+v, want %+v", c.Accounts, wantAccounts)
	}

	// A body naming nothing changes nothing.
	rec = f.do(t, aliceID, http.MethodPatch, path, `{}`)
	wantStatus(t, rec, http.StatusOK)
	decodeAssistant(t, rec, &c)
	if c.Name != "Helper" || c.Permission != "draft" {
		t.Errorf("after an empty edit = %+v, want it unchanged", c)
	}

	// Someone else's connection doesn't exist for them.
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPatch, path, `{"name":"Mine"}`},
		{http.MethodPost, path + "/revoke", ""},
		{http.MethodDelete, path, ""},
		{http.MethodGet, path + "/activity", ""},
	} {
		wantAssistantError(t, f.do(t, bobID, req.method, req.path, req.body), http.StatusNotFound, "not_found")
	}

	rec = f.do(t, aliceID, http.MethodPost, path+"/revoke", "")
	wantStatus(t, rec, http.StatusOK)
	decodeAssistant(t, rec, &c)
	if c.RevokedAt == nil {
		t.Fatal("revoke answered no revokedAt")
	}
	revokedAt := *c.RevokedAt

	// Revoking again keeps the first time.
	rec = f.do(t, aliceID, http.MethodPost, path+"/revoke", "")
	wantStatus(t, rec, http.StatusOK)
	decodeAssistant(t, rec, &c)
	if c.RevokedAt == nil || !c.RevokedAt.Equal(revokedAt) {
		t.Errorf("second revoke revokedAt = %v, want %v", c.RevokedAt, revokedAt)
	}

	// A revoked connection can be renamed, not given other accounts or permission.
	wantAssistantError(t, f.do(t, aliceID, http.MethodPatch, path, `{"permission":"read"}`), http.StatusConflict, "revoked")
	wantAssistantError(t, f.do(t, aliceID, http.MethodPatch, path, `{"accountIds":["`+alicePrimary+`"]}`), http.StatusConflict, "revoked")
	rec = f.do(t, aliceID, http.MethodPatch, path, `{"name":"Old helper"}`)
	wantStatus(t, rec, http.StatusOK)
	decodeAssistant(t, rec, &c)
	if c.Name != "Old helper" || c.RevokedAt == nil {
		t.Errorf("renamed revoked = %+v, want the new name and still revoked", c)
	}

	rec = f.do(t, aliceID, http.MethodDelete, path, "")
	wantStatus(t, rec, http.StatusNoContent)
	if rec.Body.Len() != 0 {
		t.Errorf("delete body = %q, want none", rec.Body.String())
	}
	wantAssistantError(t, f.do(t, aliceID, http.MethodDelete, path, ""), http.StatusNotFound, "not_found")
	wantAssistantError(t, f.do(t, aliceID, http.MethodPatch, "/api/v1/assistants/not-an-id", `{"name":"x"}`), http.StatusNotFound, "not_found")
}

func TestAssistants_Activity(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	id := f.create(t, "Claude")
	other := f.create(t, "Other")
	assistants := auth.NewAssistants(f.store)
	ctx := context.Background()
	at := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	count, uid := 3, uint32(42)
	record := func(e auth.AssistantActivity) {
		t.Helper()
		if err := assistants.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// The oldest entry names an account that has since gone, and one is
	// another connection's.
	record(auth.AssistantActivity{ConnectionID: id, At: at, Tool: "list_messages", AccountID: "20000000-0000-4000-8000-000000000099", Folder: "INBOX", Count: &count, Outcome: auth.AssistantOK})
	record(auth.AssistantActivity{ConnectionID: other, At: at, Tool: "search", Outcome: auth.AssistantOK})
	record(auth.AssistantActivity{ConnectionID: id, At: at, Tool: "create_draft", AccountID: aliceOther, Folder: "Drafts", DraftUID: &uid, Outcome: auth.AssistantOK})
	for i := range auth.AssistantActivityPageSize {
		record(auth.AssistantActivity{ConnectionID: id, At: at.Add(time.Duration(i+1) * time.Second), Tool: "list_accounts", Outcome: auth.AssistantRefused, Reason: "rate"})
	}

	type page struct {
		Entries []map[string]any `json:"entries"`
		Next    *int64           `json:"next"`
	}
	rec := f.do(t, aliceID, http.MethodGet, "/api/v1/assistants/"+id+"/activity", "")
	wantStatus(t, rec, http.StatusOK)
	var first page
	decodeAssistant(t, rec, &first)
	if len(first.Entries) != auth.AssistantActivityPageSize || first.Next == nil {
		t.Fatalf("first page has %d entries, next %v; want %d and a next", len(first.Entries), first.Next, auth.AssistantActivityPageSize)
	}
	newest := first.Entries[0]
	if newest["tool"] != "list_accounts" || newest["outcome"] != "refused" || newest["reason"] != "rate" {
		t.Errorf("newest = %v, want the last refused list_accounts", newest)
	}
	for _, key := range []string{"account", "folder", "count", "draftUid"} {
		if v, ok := newest[key]; !ok || v != nil {
			t.Errorf("newest %s = %v (present %v), want null", key, v, ok)
		}
	}
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(newest["at"])); err != nil {
		t.Errorf("at %v is not RFC 3339: %v", newest["at"], err)
	}
	lastID := first.Entries[len(first.Entries)-1]["id"]
	if fmt.Sprint(lastID) != strconv.FormatInt(*first.Next, 10) {
		t.Errorf("next = %d, want the last entry's id %v", *first.Next, lastID)
	}

	rec = f.do(t, aliceID, http.MethodGet, "/api/v1/assistants/"+id+"/activity?before="+strconv.FormatInt(*first.Next, 10), "")
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"next":null`) {
		t.Errorf("last page body = %s, want next null", rec.Body.String())
	}
	var last page
	decodeAssistant(t, rec, &last)
	if len(last.Entries) != 2 {
		t.Fatalf("last page = %v, want this connection's two oldest entries", last.Entries)
	}
	draft, gone := last.Entries[0], last.Entries[1]
	if fmt.Sprint(draft["account"]) != fmt.Sprint(map[string]any{"id": aliceOther, "address": "alice@example.org"}) ||
		draft["folder"] != "Drafts" || draft["draftUid"] != float64(42) || draft["count"] != nil || draft["reason"] != nil {
		t.Errorf("draft entry = %v", draft)
	}
	if gone["account"] != nil || gone["folder"] != "INBOX" || gone["count"] != float64(3) {
		t.Errorf("entry of a removed account = %v, want account null, INBOX, count 3", gone)
	}

	for _, bad := range []string{"0", "-1", "x", "1.5"} {
		wantAssistantError(t, f.do(t, aliceID, http.MethodGet, "/api/v1/assistants/"+id+"/activity?before="+bad, ""), http.StatusBadRequest, "bad_request")
	}

	// A connection with no activity has an empty last page.
	fresh := f.create(t, "Fresh")
	rec = f.do(t, aliceID, http.MethodGet, "/api/v1/assistants/"+fresh+"/activity", "")
	wantStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); !strings.Contains(got, `"entries":[]`) || !strings.Contains(got, `"next":null`) {
		t.Errorf("empty activity = %s, want entries [] and next null", got)
	}
}

func TestAssistants_TurnedOff(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	id := f.create(t, "Claude")
	f.off["alice@example.com"] = true
	path := "/api/v1/assistants/" + id

	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/assistants", ""},
		{http.MethodPost, "/api/v1/assistants", `{"name":"Claude","permission":"read","accountIds":["` + alicePrimary + `"]}`},
		{http.MethodPatch, path, `{"name":"New"}`},
		{http.MethodPost, path + "/revoke", ""},
		{http.MethodDelete, path, ""},
		{http.MethodGet, path + "/activity", ""},
	} {
		t.Run(req.method+" "+req.path, func(t *testing.T) {
			wantAssistantError(t, f.do(t, aliceID, req.method, req.path, req.body), http.StatusNotFound, "assistants_off")
		})
	}
	c, err := f.store.GetAssistantConnection(context.Background(), aliceID, id)
	if err != nil || c.Name != "Claude" || c.Revoked() {
		t.Errorf("connection after refused calls = %+v, %v; want it untouched", c, err)
	}

	// The switch is per person: bob still reaches his.
	wantStatus(t, f.do(t, bobID, http.MethodGet, "/api/v1/assistants", ""), http.StatusOK)
}

func TestAssistants_Unauthenticated(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	wantAssistantError(t, f.do(t, "", http.MethodGet, "/api/v1/assistants", ""), http.StatusUnauthorized, "unauthenticated")
}

func TestAssistants_StoredUserFails(t *testing.T) {
	t.Parallel()
	f := newAssistantFixture(t)
	rec := f.do(t, "10000000-0000-4000-8000-000000000009", http.MethodGet, "/api/v1/assistants", "")
	body := wantAssistantError(t, rec, http.StatusInternalServerError, "internal_error")
	if body["message"] != internalErrorMessage {
		t.Errorf("message = %v, want the generic one", body["message"])
	}
}
