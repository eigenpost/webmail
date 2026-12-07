package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// memPreferences is an in-memory PreferencesStore with the Store
// contract's behaviour (internal/auth/preferences_test.go): merge with
// auth.MergePreferences, a refused patch changes nothing, an empty patch
// writes nothing.
type memPreferences struct {
	mu      sync.Mutex
	docs    map[string]auth.Preferences
	updated map[string]time.Time
	now     time.Time
}

func newMemPreferences() *memPreferences {
	return &memPreferences{
		docs:    map[string]auth.Preferences{},
		updated: map[string]time.Time{},
		now:     time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC),
	}
}

func (m *memPreferences) GetPreferences(ctx context.Context, userID string) (auth.Preferences, *time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	doc, ok := m.docs[userID]
	if !ok {
		return auth.Preferences{}, nil, nil
	}
	updated := m.updated[userID]
	return copyPrefs(doc), &updated, nil
}

func (m *memPreferences) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (auth.Preferences, *time.Time, error) {
	if len(patch) == 0 {
		return m.GetPreferences(ctx, userID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	merged, err := auth.MergePreferences(m.docs[userID], patch)
	if err != nil {
		return nil, nil, err
	}
	m.now = m.now.Add(time.Second)
	m.docs[userID] = merged
	m.updated[userID] = m.now
	updated := m.now
	return copyPrefs(merged), &updated, nil
}

func copyPrefs(p auth.Preferences) auth.Preferences {
	out := make(auth.Preferences, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

// failingPreferences fails every call with an error whose text must not
// reach the client.
type failingPreferences struct{}

var errPreferencesDB = errors.New("pq: connection to 10.0.0.1 refused")

func (failingPreferences) GetPreferences(ctx context.Context, userID string) (auth.Preferences, *time.Time, error) {
	return nil, nil, errPreferencesDB
}

func (failingPreferences) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (auth.Preferences, *time.Time, error) {
	return nil, nil, errPreferencesDB
}

// preferencesServer mounts the routes as cmd/server/main.go does, behind
// RequireAccessToken, and returns a request helper for a token.
func preferencesServer(t *testing.T, store PreferencesStore) (*auth.TokenSigner, func(token, method, body string) *httptest.ResponseRecorder) {
	t.Helper()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	h := RequireAccessToken(enc, AccessCheck{})(NewPreferencesHandlers(store))
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/preferences", h)
	mux.Handle("PATCH /api/v1/preferences", h)
	do := func(token, method, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/preferences", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	return enc, do
}

type preferencesReplyBody struct {
	Preferences map[string]json.RawMessage `json:"preferences"`
	UpdatedAt   *string                    `json:"updatedAt"`
}

type errorReplyBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// canonicalJSON re-encodes a JSON document so two documents compare equal
// whatever their key order or spacing.
func canonicalJSON(t *testing.T, doc string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("canonicalJSON(%s): %v", doc, err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("canonicalJSON(%s): %v", doc, err)
	}
	return string(out)
}

func decodePreferencesReply(t *testing.T, rec *httptest.ResponseRecorder) (string, *string) {
	t.Helper()
	var body preferencesReplyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if body.Preferences == nil {
		t.Fatalf("preferences missing or null: %s", rec.Body.String())
	}
	doc, err := json.Marshal(body.Preferences)
	if err != nil {
		t.Fatalf("encode preferences: %v", err)
	}
	return canonicalJSON(t, string(doc)), body.UpdatedAt
}

func TestPreferences_GetNothingSaved(t *testing.T) {
	t.Parallel()
	enc, do := preferencesServer(t, newMemPreferences())
	rec := do(accessTokenFor(t, enc, "user-1", "alice@example.com"), http.MethodGet, "")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"preferences":{},"updatedAt":null}` {
		t.Fatalf("body = %s, want {\"preferences\":{},\"updatedAt\":null}", got)
	}
}

func TestPreferences_SignedOut(t *testing.T) {
	t.Parallel()
	_, do := preferencesServer(t, newMemPreferences())
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		body := ""
		if method == http.MethodPatch {
			body = `{"theme":"dark"}`
		}
		wantStatus(t, do("", method, body), http.StatusUnauthorized)
	}
}

// TestPreferences_ContractVectors runs every vector in
// docs/api/preferences.md#test-vectors-preferences through PATCH, each from its
// stored-before document.
func TestPreferences_ContractVectors(t *testing.T) {
	t.Parallel()
	big := `{"future":"` + strings.Repeat("x", auth.MaxPreferencesBytes) + `"}`
	overBody := `{"theme":"dark"` + strings.Repeat(" ", maxPreferencesBodyBytes) + `}`

	for _, tc := range []struct {
		name      string
		stored    string // stored before; "" for nothing saved
		patch     string
		status    int
		want      string // merged document on 200
		wantField string // field the 400 message names, if any
	}{
		{name: "set theme", patch: `{"theme":"dark"}`, status: 200, want: `{"theme":"dark"}`},
		{name: "add clock", stored: `{"theme":"dark"}`, patch: `{"clock":"24h"}`, status: 200, want: `{"theme":"dark","clock":"24h"}`},
		{name: "null removes", stored: `{"theme":"dark","clock":"24h"}`, patch: `{"theme":null}`, status: 200, want: `{"clock":"24h"}`},
		{name: "bad theme", patch: `{"theme":"blue"}`, status: 400, wantField: "theme"},
		{name: "bad density", patch: `{"density":"cozy"}`, status: 400, wantField: "density"},
		{name: "sidebar too narrow", patch: `{"sidebarWidth":191}`, status: 400, wantField: "sidebarWidth"},
		{name: "sidebar too wide", patch: `{"sidebarWidth":321}`, status: 400, wantField: "sidebarWidth"},
		{name: "list lowest", patch: `{"listWidth":288}`, status: 200, want: `{"listWidth":288}`},
		{name: "list highest", patch: `{"listWidth":640}`, status: 200, want: `{"listWidth":640}`},
		{name: "list fractional", patch: `{"listWidth":400.5}`, status: 400, wantField: "listWidth"},
		{name: "unknown kept", stored: `{"theme":"dark"}`, patch: `{"future":{"x":1}}`, status: 200, want: `{"theme":"dark","future":{"x":1}}`},
		{name: "text size and pictures", patch: `{"textSize":"large","senderPictures":false}`, status: 200, want: `{"textSize":"large","senderPictures":false}`},
		{name: "bad text size", patch: `{"textSize":"huge"}`, status: 400, wantField: "textSize"},
		{name: "boolean as string", patch: `{"previewLine":"no"}`, status: 400, wantField: "previewLine"},
		{name: "bad undo seconds", patch: `{"undoSeconds":7}`, status: 400, wantField: "undoSeconds"},
		{name: "swipes", patch: `{"swipeLeft":"delete","swipeRight":"none"}`, status: 200, want: `{"swipeLeft":"delete","swipeRight":"none"}`},
		{name: "bad confirm delete", patch: `{"confirmDelete":"sometimes"}`, status: 400, wantField: "confirmDelete"},
		{name: "compose format", patch: `{"composeFormat":"plain"}`, status: 200, want: `{"composeFormat":"plain"}`},
		{name: "bad compose format", patch: `{"composeFormat":"html"}`, status: 400, wantField: "composeFormat"},
		{name: "conversations", patch: `{"conversations":false}`, status: 200, want: `{"conversations":false}`},
		{name: "bad conversations", patch: `{"conversations":"yes"}`, status: 400, wantField: "conversations"},
		// The folder order rows of the contract's vectors.
		{name: "folder order", patch: `{"folderOrder:a1":["Work","Bills"]}`, status: 200, want: `{"folderOrder:a1":["Work","Bills"]}`},
		{name: "folder order empty", patch: `{"folderOrder:a1":[]}`, status: 200, want: `{"folderOrder:a1":[]}`},
		{name: "folder order removed", stored: `{"folderOrder:a1":["Work"]}`, patch: `{"folderOrder:a1":null}`, status: 200, want: `{}`},
		{name: "folder order not a list", patch: `{"folderOrder:a1":"Work"}`, status: 400, wantField: "folderOrder:a1"},
		{name: "folder order not names", patch: `{"folderOrder:a1":["Work",1]}`, status: 400, wantField: "folderOrder:a1"},
		{name: "folder order twice", patch: `{"folderOrder:a1":["Work","Work"]}`, status: 400, wantField: "folderOrder:a1"},
		{name: "folder order empty name", patch: `{"folderOrder:a1":[""]}`, status: 400, wantField: "folderOrder:a1"},
		{name: "folder order of 501", patch: `{"folderOrder:a1":["F0","F1","F2","F3","F4","F5","F6","F7","F8","F9","F10","F11","F12","F13","F14","F15","F16","F17","F18","F19","F20","F21","F22","F23","F24","F25","F26","F27","F28","F29","F30","F31","F32","F33","F34","F35","F36","F37","F38","F39","F40","F41","F42","F43","F44","F45","F46","F47","F48","F49","F50","F51","F52","F53","F54","F55","F56","F57","F58","F59","F60","F61","F62","F63","F64","F65","F66","F67","F68","F69","F70","F71","F72","F73","F74","F75","F76","F77","F78","F79","F80","F81","F82","F83","F84","F85","F86","F87","F88","F89","F90","F91","F92","F93","F94","F95","F96","F97","F98","F99","F100","F101","F102","F103","F104","F105","F106","F107","F108","F109","F110","F111","F112","F113","F114","F115","F116","F117","F118","F119","F120","F121","F122","F123","F124","F125","F126","F127","F128","F129","F130","F131","F132","F133","F134","F135","F136","F137","F138","F139","F140","F141","F142","F143","F144","F145","F146","F147","F148","F149","F150","F151","F152","F153","F154","F155","F156","F157","F158","F159","F160","F161","F162","F163","F164","F165","F166","F167","F168","F169","F170","F171","F172","F173","F174","F175","F176","F177","F178","F179","F180","F181","F182","F183","F184","F185","F186","F187","F188","F189","F190","F191","F192","F193","F194","F195","F196","F197","F198","F199","F200","F201","F202","F203","F204","F205","F206","F207","F208","F209","F210","F211","F212","F213","F214","F215","F216","F217","F218","F219","F220","F221","F222","F223","F224","F225","F226","F227","F228","F229","F230","F231","F232","F233","F234","F235","F236","F237","F238","F239","F240","F241","F242","F243","F244","F245","F246","F247","F248","F249","F250","F251","F252","F253","F254","F255","F256","F257","F258","F259","F260","F261","F262","F263","F264","F265","F266","F267","F268","F269","F270","F271","F272","F273","F274","F275","F276","F277","F278","F279","F280","F281","F282","F283","F284","F285","F286","F287","F288","F289","F290","F291","F292","F293","F294","F295","F296","F297","F298","F299","F300","F301","F302","F303","F304","F305","F306","F307","F308","F309","F310","F311","F312","F313","F314","F315","F316","F317","F318","F319","F320","F321","F322","F323","F324","F325","F326","F327","F328","F329","F330","F331","F332","F333","F334","F335","F336","F337","F338","F339","F340","F341","F342","F343","F344","F345","F346","F347","F348","F349","F350","F351","F352","F353","F354","F355","F356","F357","F358","F359","F360","F361","F362","F363","F364","F365","F366","F367","F368","F369","F370","F371","F372","F373","F374","F375","F376","F377","F378","F379","F380","F381","F382","F383","F384","F385","F386","F387","F388","F389","F390","F391","F392","F393","F394","F395","F396","F397","F398","F399","F400","F401","F402","F403","F404","F405","F406","F407","F408","F409","F410","F411","F412","F413","F414","F415","F416","F417","F418","F419","F420","F421","F422","F423","F424","F425","F426","F427","F428","F429","F430","F431","F432","F433","F434","F435","F436","F437","F438","F439","F440","F441","F442","F443","F444","F445","F446","F447","F448","F449","F450","F451","F452","F453","F454","F455","F456","F457","F458","F459","F460","F461","F462","F463","F464","F465","F466","F467","F468","F469","F470","F471","F472","F473","F474","F475","F476","F477","F478","F479","F480","F481","F482","F483","F484","F485","F486","F487","F488","F489","F490","F491","F492","F493","F494","F495","F496","F497","F498","F499","F500"]}`, status: 400, wantField: "folderOrder:a1"},
		{name: "array body", patch: `[]`, status: 400},
		{name: "string body", patch: `"x"`, status: 400},
		{name: "document over the cap", patch: big, status: 400},
		{name: "body over the cap", patch: overBody, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemPreferences()
			enc, do := preferencesServer(t, store)
			token := accessTokenFor(t, enc, "user-1", "alice@example.com")
			if tc.stored != "" {
				wantStatus(t, do(token, http.MethodPatch, tc.stored), http.StatusOK)
			}
			before := strings.TrimSpace(do(token, http.MethodGet, "").Body.String())

			rec := do(token, http.MethodPatch, tc.patch)
			wantStatus(t, rec, tc.status)

			if tc.status == http.StatusOK {
				doc, updatedAt := decodePreferencesReply(t, rec)
				if want := canonicalJSON(t, tc.want); doc != want {
					t.Fatalf("preferences = %s, want %s", doc, want)
				}
				if updatedAt == nil {
					t.Fatalf("updatedAt is null after a change: %s", rec.Body.String())
				}
				if _, err := time.Parse(time.RFC3339, *updatedAt); err != nil {
					t.Fatalf("updatedAt %q is not RFC 3339: %v", *updatedAt, err)
				}
				// The next GET returns the same document.
				got, _ := decodePreferencesReply(t, do(token, http.MethodGet, ""))
				if got != doc {
					t.Fatalf("GET after PATCH = %s, PATCH returned %s", got, doc)
				}
				return
			}

			var e errorReplyBody
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "invalid_request" {
				t.Fatalf("body = %s, want error invalid_request", rec.Body.String())
			}
			if e.Message == "" {
				t.Fatalf("400 without a message: %s", rec.Body.String())
			}
			if tc.wantField != "" && !strings.HasPrefix(e.Message, tc.wantField+":") {
				t.Fatalf("message = %q, want it to name %s", e.Message, tc.wantField)
			}
			if after := strings.TrimSpace(do(token, http.MethodGet, "").Body.String()); after != before {
				t.Fatalf("refused patch changed the document: before %s, after %s", before, after)
			}
		})
	}
}

// TestPreferences_BodyLimitBoundary: a body of exactly the cap is read;
// one byte more is refused.
func TestPreferences_BodyLimitBoundary(t *testing.T) {
	t.Parallel()
	enc, do := preferencesServer(t, newMemPreferences())
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")

	head := `{"theme":"dark"`
	exact := head + strings.Repeat(" ", maxPreferencesBodyBytes-len(head)-1) + `}`
	if len(exact) != maxPreferencesBodyBytes {
		t.Fatalf("test body is %d bytes, want %d", len(exact), maxPreferencesBodyBytes)
	}
	wantStatus(t, do(token, http.MethodPatch, exact), http.StatusOK)

	over := head + strings.Repeat(" ", maxPreferencesBodyBytes-len(head)) + `}`
	rec := do(token, http.MethodPatch, over)
	wantStatus(t, rec, http.StatusBadRequest)
	var e errorReplyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "invalid_request" {
		t.Fatalf("body = %s, want error invalid_request", rec.Body.String())
	}
}

func TestPreferences_UserIsolation(t *testing.T) {
	t.Parallel()
	enc, do := preferencesServer(t, newMemPreferences())
	alice := accessTokenFor(t, enc, "user-alice", "alice@example.com")
	bob := accessTokenFor(t, enc, "user-bob", "bob@example.com")

	wantStatus(t, do(alice, http.MethodPatch, `{"theme":"dark"}`), http.StatusOK)
	rec := do(bob, http.MethodGet, "")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"preferences":{},"updatedAt":null}` {
		t.Fatalf("bob sees %s, want nothing saved", got)
	}
}

func TestPreferences_StoreFailureIsGeneric(t *testing.T) {
	t.Parallel()
	enc, do := preferencesServer(t, failingPreferences{})
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		body := ""
		if method == http.MethodPatch {
			body = `{"theme":"dark"}`
		}
		rec := do(token, method, body)
		if rec.Code < 500 {
			t.Fatalf("%s status = %d, want 5xx; body = %s", method, rec.Code, rec.Body.String())
		}
		if bytes.Contains(rec.Body.Bytes(), []byte("10.0.0.1")) || bytes.Contains(rec.Body.Bytes(), []byte("pq:")) {
			t.Fatalf("%s 5xx body leaks the store error: %s", method, rec.Body.String())
		}
	}
}
