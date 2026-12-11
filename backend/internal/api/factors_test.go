package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

func factorBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestLoginAsksForTheServersFactor(t *testing.T) {
	t.Parallel()
	var origin string
	svc := &fakeAuthService{LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
		origin = req.Origin
		return auth.LoginResult{}, &auth.ErrTwoFactorRequired{
			PendingLoginToken: "pending-1", Factors: []string{"totp", "passkey", "email", "recovery"},
			Passkey: json.RawMessage(`{"publicKey":{"challenge":"abc"}}`), EmailHint: "b***@example.net",
		}
	}}
	req := httptest.NewRequest(http.MethodPost, "https://mail.example.org/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	req.Header.Set("Origin", "https://mail.example.org")
	rec := httptest.NewRecorder()
	NewAuthHandlers(svc, true).ServeHTTP(rec, req)

	body := factorBody(t, rec)
	want := map[string]any{
		"status": "two_factor_required", "pendingLoginToken": "pending-1",
		"factors":   []any{"totp", "passkey", "email", "recovery"},
		"passkey":   map[string]any{"publicKey": map[string]any{"challenge": "abc"}},
		"emailHint": "b***@example.net",
	}
	if rec.Code != http.StatusOK || !reflect.DeepEqual(body, want) {
		t.Fatalf("%d %v, want %v", rec.Code, body, want)
	}
	if origin != "https://mail.example.org" {
		t.Errorf("origin %q", origin)
	}
}

func TestLoginWithoutPasskeyAnswersNull(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
		return auth.LoginResult{}, &auth.ErrTwoFactorRequired{PendingLoginToken: "pending-1", Factors: []string{"totp", "recovery"}}
	}}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	NewAuthHandlers(svc, true).ServeHTTP(rec, req)
	body := factorBody(t, rec)
	if v, ok := body["passkey"]; !ok || v != nil {
		t.Errorf("passkey = %v (present %v), want null", v, ok)
	}
	if v, ok := body["emailHint"]; !ok || v != nil {
		t.Errorf("emailHint = %v (present %v), want null", v, ok)
	}
}

func TestLoginAnswersSetupRequired(t *testing.T) {
	t.Parallel()
	result := auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u1", ExpiresAt: time.Now().Add(time.Hour)}, AccessToken: "a", AccessTokenExpiresAt: time.Now()}
	for _, setup := range []bool{false, true} {
		result.SetupRequired = setup
		svc := &fakeAuthService{LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) { return result, nil }}
		rec := httptest.NewRecorder()
		NewAuthHandlers(svc, true).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON())))
		body := factorBody(t, rec)
		if v, ok := body["setupRequired"]; setup != ok || (ok && v != true) || len(rec.Result().Cookies()) != 1 {
			t.Errorf("setup %v: body %v", setup, body)
		}
	}
}

func TestSecondFactorWithAPasskey(t *testing.T) {
	t.Parallel()
	var got string
	svc := &fakeAuthService{CompleteTwoFactorPasskeyFunc: func(token string, assertion json.RawMessage, clientIP netip.Addr) (auth.LoginResult, error) {
		got = token + " " + string(assertion)
		return auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u1"}, AccessToken: "a"}, nil
	}}
	rec := httptest.NewRecorder()
	NewAuthHandlers(svc, true).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/2fa",
		strings.NewReader(`{"pendingLoginToken":"pending-1","passkey":{"id":"good"}}`)))
	if rec.Code != http.StatusOK || got != `pending-1 {"id":"good"}` {
		t.Fatalf("%d %s; service got %q", rec.Code, rec.Body.String(), got)
	}
}

func TestPasskeySignInRoutes(t *testing.T) {
	t.Parallel()
	var loginReq auth.PasskeyLogin
	svc := &fakeAuthService{
		PasskeyOptionsFunc: func(origin string) (auth.PasskeyChallenge, error) {
			if origin != "https://mail.example.org" {
				return auth.PasskeyChallenge{}, auth.ErrPasskeysOff
			}
			return auth.PasskeyChallenge{Options: json.RawMessage(`{"publicKey":{}}`), Token: "pk-1"}, nil
		},
		PasskeyLoginFunc: func(req auth.PasskeyLogin) (auth.LoginResult, error) {
			loginReq = req
			if req.Token != "pk-1" {
				return auth.LoginResult{}, auth.ErrInvalidCredentials
			}
			return auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u1"}, AccessToken: "a"}, nil
		},
	}
	h := NewAuthHandlers(svc, true)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://mail.example.org/api/v1/auth/login/passkey/options", nil))
	if body := factorBody(t, rec); rec.Code != http.StatusOK || body["passkeyToken"] != "pk-1" || body["options"] == nil {
		t.Fatalf("options: %d %v", rec.Code, body)
	}
	// An Origin header for another host isn't the page's.
	req := httptest.NewRequest(http.MethodPost, "https://mail.example.org/api/v1/auth/login/passkey/options", nil)
	req.Header.Set("Origin", "https://evil.example.net")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("options with a foreign Origin: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://mail.example.org/api/v1/auth/login/passkey", strings.NewReader(`{"passkeyToken":"pk-1","passkey":{"id":"good"}}`)))
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	if loginReq.Origin != "https://mail.example.org" || loginReq.Host != "mail.example.org" || string(loginReq.Passkey) != `{"id":"good"}` {
		t.Errorf("service got %+v", loginReq)
	}
	for _, body := range []string{`{"passkeyToken":"pk-2","passkey":{"id":"good"}}`, `{"passkeyToken":"pk-1"}`} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://mail.example.org/api/v1/auth/login/passkey", strings.NewReader(body)))
		if rec.Code != http.StatusUnauthorized || factorBody(t, rec)["error"] != "invalid_credentials" {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestSignInOptionsSayWhetherPasskeysWork(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		svc := &fakeAuthService{PasskeysOn: on}
		rec := httptest.NewRecorder()
		NewAccountRecoveryHandlers(svc, true, nil, nil, nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/options", nil))
		if body := factorBody(t, rec); body["passkeys"] != on {
			t.Errorf("passkeys on %v: %v", on, body)
		}
	}
}

func TestSetupGateLetsOnlyTheFactorRoutesThrough(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := UserFromContext(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"setup": user.SecondFactorSetup})
	}))
	for _, tc := range []struct {
		setup  bool
		path   string
		status int
	}{
		{true, "/api/v1/auth/factors", 200},
		{true, "/api/v1/auth/factors/totp/finish", 200},
		{true, "/api/v1/auth/factors/7", 200},
		{true, "/api/v1/accounts", 403},
		{true, "/api/v1/auth/factorsx", 403},
		{true, "/api/v1/auth/2fa/enroll", 403},
		{false, "/api/v1/accounts", 200},
	} {
		token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "u1", ExpiresAt: time.Now().Add(time.Minute), SecondFactorSetup: tc.setup, SignIn: "bob@example.org"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("setup %v %s: %d %s, want %d", tc.setup, tc.path, rec.Code, rec.Body.String(), tc.status)
			continue
		}
		if tc.status == 403 && factorBody(t, rec)["error"] != "second_factor_setup_required" {
			t.Errorf("%s: %s", tc.path, rec.Body.String())
		}
	}
}

func TestOwnTwoFactorRoutesAnswerManagedByServer(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		EnrollTwoFactorFunc: func(string) (auth.TwoFactorEnrollment, error) {
			return auth.TwoFactorEnrollment{}, auth.ErrManagedByServer
		},
		VerifyTwoFactorFunc: func(string, string) ([]string, error) { return nil, auth.ErrManagedByServer },
	}
	for _, path := range []string{"/api/v1/auth/2fa/enroll", "/api/v1/auth/2fa/verify"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"code":"123456"}`))
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: "u1"}))
		rec := httptest.NewRecorder()
		NewTwoFactorHandlers(svc).ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || factorBody(t, rec)["error"] != "managed_by_server" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

// fakeFactors is the identity service's factor endpoints for one account.
type fakeFactors struct {
	mu      sync.Mutex
	factors []identity.Factor
	err     error // answers every call when set
	calls   []string
}

func (f *fakeFactors) call(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	return f.err
}

func (f *fakeFactors) ListFactors(ctx context.Context, userID, accountID string) (identity.FactorList, error) {
	if err := f.call("list"); err != nil {
		return identity.FactorList{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return identity.FactorList{Factors: append([]identity.Factor(nil), f.factors...), RecoveryCodesLeft: 8}, nil
}

func (f *fakeFactors) BeginTOTP(ctx context.Context, userID, accountID string) (identity.TOTPEnrollment, error) {
	return identity.TOTPEnrollment{EnrollToken: "et", Secret: "JBSWY3DPEHPK3PXP", URI: "otpauth://totp/x"}, f.call("totp")
}

func (f *fakeFactors) FinishTOTP(ctx context.Context, userID, accountID, enrollToken, code, name string) (identity.Factor, []string, error) {
	if err := f.call("totp/finish " + code + " " + name); err != nil {
		return identity.Factor{}, nil, err
	}
	if code != "123456" {
		return identity.Factor{}, nil, fmt.Errorf("fake: %w", identity.ErrInvalidCode)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	factor := identity.Factor{ID: int64(len(f.factors) + 1), Type: "totp", Name: name, Created: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	var codes []string
	if len(f.factors) == 0 {
		codes = []string{"AAAABBBBCCCCDDDD"}
	}
	f.factors = append(f.factors, factor)
	return factor, codes, nil
}

func (f *fakeFactors) BeginPasskey(ctx context.Context, userID, accountID, rpID, origin string) (identity.PasskeyEnrollment, error) {
	return identity.PasskeyEnrollment{EnrollToken: "et", Options: json.RawMessage(`{"publicKey":{}}`)}, f.call("passkey " + rpID + " " + origin)
}

func (f *fakeFactors) FinishPasskey(ctx context.Context, userID, accountID, enrollToken string, credential json.RawMessage, origin, name string) (identity.Factor, []string, error) {
	if err := f.call("passkey/finish " + origin); err != nil {
		return identity.Factor{}, nil, err
	}
	if string(credential) != `{"id":"new"}` {
		return identity.Factor{}, nil, identity.ErrInvalidCredential
	}
	return identity.Factor{ID: 5, Type: "passkey", Name: name}, nil, nil
}

func (f *fakeFactors) RemoveFactor(ctx context.Context, userID, accountID string, id int64) error {
	if err := f.call(fmt.Sprintf("remove %d", id)); err != nil {
		return err
	}
	return identity.ErrLastFactor
}

func (f *fakeFactors) BeginEmail(ctx context.Context, userID, accountID, address string) (string, error) {
	if err := f.call("email " + address); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, factor := range f.factors {
		if factor.Type == "email" {
			return "", fmt.Errorf("fake: %w", identity.ErrExists)
		}
	}
	return "et-email", nil
}

func (f *fakeFactors) FinishEmail(ctx context.Context, userID, accountID, enrollToken, code string) (identity.Factor, []string, error) {
	if err := f.call("email/finish " + enrollToken + " " + code); err != nil {
		return identity.Factor{}, nil, err
	}
	if code != "654321" {
		return identity.Factor{}, nil, fmt.Errorf("fake: %w", identity.ErrInvalidCode)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	factor := identity.Factor{ID: int64(len(f.factors) + 1), Type: "email", Name: "b***@example.net", Created: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	f.factors = append(f.factors, factor)
	return factor, nil, nil
}

func (f *fakeFactors) RegenerateRecoveryCodes(ctx context.Context, userID, accountID string) ([]string, error) {
	return []string{"AAAABBBBCCCCDDDD"}, f.call("recovery")
}

// factorsFixture is the factor routes for u1, whose primary account a1 is on
// the bundled server.
type factorsFixture struct {
	t       *testing.T
	service *fakeFactors
	setup   bool
	// recovery is u1's confirmed recovery address, "" for none; adopted
	// the addresses made it since.
	recovery string
	adopted  []string
	grants   []string // "token action" of each grant asked
	h        http.Handler
}

func newFactorsFixture(t *testing.T) *factorsFixture {
	f := &factorsFixture{t: t, service: &fakeFactors{}, recovery: "bob@example.net"}
	auth := &fakeAuthService{
		SecondFactorAccountFunc: func(userID string) (auth.MailAccount, error) {
			return auth.MailAccount{ID: "a1", IMAPUsername: "bob@example.org"}, nil
		},
		SecondFactorSetupFunc: func(string) (bool, error) { return f.setup, nil },
		EmailFactorAddressFunc: func(userID, requested string) (string, bool, error) {
			switch {
			case f.recovery != "":
				return f.recovery, true, nil
			case requested == "" || requested == "bob@example.org":
				return "", false, auth.ErrInvalidAddress
			default:
				return requested, false, nil
			}
		},
		AdoptRecoveryAddressFunc: func(userID, address string) error {
			f.adopted = append(f.adopted, address)
			f.recovery = address
			return nil
		},
		WithGrantFunc: func(userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error {
			f.grants = append(f.grants, token+" "+string(action))
			if token != "g1" {
				return auth.ErrVerificationRequired
			}
			return do(context.Background())
		},
	}
	f.h = NewFactorHandlers(Factors{Service: f.service, Auth: auth, SecureCookies: true, Required: func(ctx context.Context, address string) (bool, error) {
		return address == "bob@example.org", nil
	}})
	return f
}

func (f *factorsFixture) do(method, path, body string) (int, map[string]any) {
	f.t.Helper()
	req := httptest.NewRequest(method, "https://mail.example.org"+path, strings.NewReader(body))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: "u1"}))
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code == http.StatusNoContent {
		return rec.Code, nil
	}
	return rec.Code, factorBody(f.t, rec)
}

func TestFactorRoutesDuringSetup(t *testing.T) {
	t.Parallel()
	f := newFactorsFixture(t)
	f.setup = true

	status, body := f.do("GET", "/api/v1/auth/factors", "")
	if status != 200 || body["required"] != true || body["recoveryCodesLeft"] != float64(8) || len(body["factors"].([]any)) != 0 {
		t.Fatalf("list: %d %v", status, body)
	}
	// No grant while setting up the first factor after signing in.
	status, body = f.do("POST", "/api/v1/auth/factors/totp", "")
	if status != 200 || body["enrollToken"] != "et" || body["provisioningUri"] != "otpauth://totp/x" || body["secret"] == "" {
		t.Fatalf("begin: %d %v", status, body)
	}
	status, body = f.do("POST", "/api/v1/auth/factors/totp/finish", `{"enrollToken":"et","code":"000000","name":"Phone"}`)
	if status != 422 || body["error"] != "invalid_code" {
		t.Fatalf("wrong code: %d %v", status, body)
	}
	status, body = f.do("POST", "/api/v1/auth/factors/totp/finish", `{"enrollToken":"et","code":" 123456 ","name":" Phone "}`)
	if status != 201 || body["factor"].(map[string]any)["name"] != "Phone" || len(body["recoveryCodes"].([]any)) != 1 {
		t.Fatalf("finish: %d %v", status, body)
	}
	if len(f.grants) != 0 {
		t.Errorf("grants asked during setup: %v", f.grants)
	}
	status, body = f.do("POST", "/api/v1/auth/factors/totp/finish", `{"enrollToken":"et","code":"123456","name":""}`)
	if status != 400 || body["field"] != "name" {
		t.Errorf("empty name: %d %v", status, body)
	}
}

func TestFactorRoutesAskForAGrant(t *testing.T) {
	t.Parallel()
	f := newFactorsFixture(t)

	// No factor yet: two_factor_on.
	if status, body := f.do("POST", "/api/v1/auth/factors/totp", `{}`); status != 403 || body["error"] != "verification_required" {
		t.Fatalf("without a grant: %d %v", status, body)
	}
	if status, _ := f.do("POST", "/api/v1/auth/factors/totp", `{"grant":"g1"}`); status != 200 {
		t.Fatalf("with a grant: %d", status)
	}
	if status, _ := f.do("POST", "/api/v1/auth/factors/totp/finish", `{"enrollToken":"et","code":"123456","name":"Phone"}`); status != 201 {
		t.Fatalf("finish: %d", status)
	}
	// With one: two_factor_manage.
	status, body := f.do("POST", "/api/v1/auth/factors/passkey", `{"grant":"g1"}`)
	if status != 200 || body["enrollToken"] != "et" {
		t.Fatalf("passkey begin: %d %v", status, body)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/totp/finish", `{"enrollToken":"et","code":"123456","name":"Tablet"}`); status != 201 || body["recoveryCodes"] != nil {
		t.Errorf("second factor: %d %v", status, body)
	}
	if status, body := f.do("DELETE", "/api/v1/auth/factors/1", `{"grant":"g1"}`); status != 409 || body["error"] != "last_factor" {
		t.Errorf("remove: %d %v", status, body)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/recovery-codes", `{"grant":"g1"}`); status != 200 || len(body["recoveryCodes"].([]any)) != 1 {
		t.Errorf("recovery codes: %d %v", status, body)
	}
	want := []string{" two_factor_on", "g1 two_factor_on", "g1 two_factor_manage", "g1 two_factor_manage", "g1 two_factor_manage"}
	if !reflect.DeepEqual(f.grants, want) {
		t.Errorf("grants %v, want %v", f.grants, want)
	}
	// The page's origin and host are the passkey's relying party.
	if !strings.Contains(strings.Join(f.service.calls, "\n"), "passkey mail.example.org https://mail.example.org") {
		t.Errorf("calls %v", f.service.calls)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/passkey/finish", `{"enrollToken":"et","credential":{"id":"bad"},"name":"Key"}`); status != 422 || body["error"] != "invalid_credential" {
		t.Errorf("refused passkey: %d %v", status, body)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/passkey/finish", `{"enrollToken":"et","credential":{"id":"new"},"name":"Key"}`); status != 201 || body["factor"].(map[string]any)["type"] != "passkey" {
		t.Errorf("passkey finish: %d %v", status, body)
	}
}

func TestFactorRoutesErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{identity.ErrInvalidToken, 409, "reauth_required"},
		{fmt.Errorf("x: %w", identity.ErrCredentials), 409, "reauth_required"},
		{identity.ErrUnavailable, 502, "imap_unavailable"},
		{identity.ErrInvalidRequest, 400, "invalid_request"},
		{errors.New("boom"), 500, "internal_error"},
	} {
		f := newFactorsFixture(t)
		f.service.err = tc.err
		if status, body := f.do("GET", "/api/v1/auth/factors", ""); status != tc.status || body["error"] != tc.code {
			t.Errorf("%v: %d %v, want %d %s", tc.err, status, body, tc.status, tc.code)
		}
	}

	// A mailbox elsewhere keeps no factor at the mail server.
	f := newFactorsFixture(t)
	f.h = NewFactorHandlers(Factors{Service: f.service, Auth: &fakeAuthService{SecondFactorAccountFunc: func(string) (auth.MailAccount, error) {
		return auth.MailAccount{}, auth.ErrFactorsNotOnServer
	}}})
	if status, body := f.do("GET", "/api/v1/auth/factors", ""); status != 404 || body["error"] != "not_supported" {
		t.Errorf("elsewhere: %d %v", status, body)
	}
	f.h = NewFactorHandlers(Factors{Auth: &fakeAuthService{}})
	if status, body := f.do("GET", "/api/v1/auth/factors", ""); status != 404 || body["error"] != "not_supported" {
		t.Errorf("no identity service: %d %v", status, body)
	}
	if status, body := f.do("DELETE", "/api/v1/auth/factors/abc", ""); status != 404 {
		t.Errorf("bad id: %d %v", status, body)
	}
}

func TestPasskeySignInOffAnswersNotSupported(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{PasskeyOptionsFunc: func(string) (auth.PasskeyChallenge, error) { return auth.PasskeyChallenge{}, auth.ErrPasskeysOff }}
	rec := httptest.NewRecorder()
	NewAuthHandlers(svc, true).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/passkey/options", nil))
	if rec.Code != http.StatusNotFound || factorBody(t, rec)["error"] != "not_supported" {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestVerifyWithAPasskey(t *testing.T) {
	t.Parallel()
	var asked string
	svc := &fakeAuthService{VerifyPasskeyOptionsFunc: func(userID string, action auth.VerifyAction, origin string) (json.RawMessage, error) {
		asked = userID + " " + string(action) + " " + origin
		switch action {
		case auth.ActionTwoFactorManage:
			return json.RawMessage(`{"publicKey":{"challenge":"c"}}`), nil
		case auth.ActionTwoFactorOn:
			return nil, auth.ErrMethodNotAllowed
		default:
			return nil, auth.ErrNoPasskey
		}
	}}
	h := withTestUser(NewAccountAccessHandlers(svc), auth.User{ID: "user-1"})
	post := func(body, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://mail.example.org/api/v1/auth/verify/passkey", strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := post(`{"action":"two_factor_manage"}`, "http://mail.example.org")
	if body := factorBody(t, rec); rec.Code != 200 || body["options"] == nil || len(body) != 1 {
		t.Fatalf("%d %v", rec.Code, body)
	}
	if asked != "user-1 two_factor_manage http://mail.example.org" {
		t.Errorf("asked %q", asked)
	}
	// Without an Origin header the page is taken to be https.
	post(`{"action":"two_factor_manage"}`, "")
	if asked != "user-1 two_factor_manage https://mail.example.org" {
		t.Errorf("without Origin: asked %q", asked)
	}
	if rec := post(`{"action":"change_password"}`, ""); rec.Code != 409 || factorBody(t, rec)["error"] != "no_passkey" {
		t.Errorf("no passkey: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(`{"action":"two_factor_on"}`, ""); rec.Code != 422 || factorBody(t, rec)["error"] != "invalid_request" {
		t.Errorf("not for this action: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVerifyErrorsFromTheMailServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{auth.ErrPasskeyRefused, 422, "invalid_credential"},
		{auth.ErrInvalidCode, 422, "invalid_code"},
		{&auth.ErrTooManyAttempts{RetryAfter: time.Minute}, 429, "too_many_attempts"},
		{&imap.ErrUnavailable{Err: errors.New("down")}, 502, "imap_unavailable"},
	} {
		svc := &fakeAuthService{VerifyFunc: func(userID string, req auth.VerifyRequest) (string, error) { return "", tc.err }}
		rec := httptest.NewRecorder()
		withTestUser(NewAccountAccessHandlers(svc), auth.User{ID: "user-1"}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify",
			strings.NewReader(`{"action":"two_factor_manage","method":"passkey","secret":"{}"}`)))
		if rec.Code != tc.status || factorBody(t, rec)["error"] != tc.code {
			t.Errorf("%v: %d %s", tc.err, rec.Code, rec.Body.String())
		}
	}
}

func TestCookieRoutesWaitForTheSecondFactor(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	pt.svc.CurrentUserFunc = func(token string) (auth.User, error) {
		return auth.User{ID: "user-alice", SecondFactorSetup: true}, nil
	}
	rec, flow, _ := pt.start("intent=add", &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"})
	if rec.Code != http.StatusForbidden || flow != nil || factorBody(t, rec)["error"] != "second_factor_setup_required" {
		t.Errorf("provider add: %d %s", rec.Code, rec.Body.String())
	}

	// Push devices are the session's: one read afresh while in setup waits.
	e := newPushEnv(t, true)
	h := RequireAccessToken(e.enc, AccessCheck{})(NewPushHandlers(PushConfig{
		Enabled: true, PublicKey: "BPublicKey", Devices: e.devices, Watcher: e.watcher,
		CurrentUser: func(ctx context.Context, token string) (auth.User, error) {
			return auth.User{ID: "alice", SecondFactorSetup: true}, nil
		},
		Origin: func(host string) string { return "https://" + host },
	}))
	e.handler = h
	p256dh, secret := subscriptionKeys(t)
	rec = e.do(t, "alice", "alice-session", http.MethodPut, deviceBody(fcmEndpoint, p256dh, secret))
	wantPushError(t, rec, http.StatusForbidden, "second_factor_setup_required")
}

func TestSecondFactorWithAnEmailedCode(t *testing.T) {
	t.Parallel()
	var got []string
	var sendErr error
	svc := &fakeAuthService{
		SendTwoFactorEmailFunc: func(token string, clientIP netip.Addr) error {
			got = append(got, "send "+token)
			return sendErr
		},
		CompleteTwoFactorEmailFunc: func(token, code string, clientIP netip.Addr) (auth.LoginResult, error) {
			got = append(got, "complete "+token+" "+code)
			if code != "654321" {
				return auth.LoginResult{}, auth.ErrInvalidCredentials
			}
			return auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u1"}, AccessToken: "a"}, nil
		},
		CompleteTwoFactorLoginFunc: func(token, code string, clientIP netip.Addr) (auth.LoginResult, error) {
			got = append(got, "code "+token+" "+code)
			return auth.LoginResult{}, auth.ErrInvalidCredentials
		},
	}
	h := NewAuthHandlers(svc, true)
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec
	}

	if rec := post("/api/v1/auth/login/2fa/email", `{"pendingLoginToken":"pending-1"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/api/v1/auth/login/2fa", `{"pendingLoginToken":"pending-1","code":"000000","method":"email"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong code: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/api/v1/auth/login/2fa", `{"pendingLoginToken":"pending-1","code":"654321","method":"email"}`); rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 1 {
		t.Errorf("right code: %d %s", rec.Code, rec.Body.String())
	}
	// Without the method a code is an authenticator or recovery code.
	post("/api/v1/auth/login/2fa", `{"pendingLoginToken":"pending-1","code":"654321"}`)
	want := []string{"send pending-1", "complete pending-1 000000", "complete pending-1 654321", "code pending-1 654321"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("service got %v, want %v", got, want)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{&auth.ErrTooManyAttempts{RetryAfter: 42 * time.Second}, 429, "too_many_attempts"},
		{auth.ErrInvalidCredentials, 401, "invalid_credentials"},
		{&imap.ErrUnavailable{Err: errors.New("down")}, 502, "imap_unavailable"},
	} {
		sendErr = tc.err
		rec := post("/api/v1/auth/login/2fa/email", `{"pendingLoginToken":"pending-1"}`)
		if rec.Code != tc.status || factorBody(t, rec)["error"] != tc.code {
			t.Errorf("%v: %d %s", tc.err, rec.Code, rec.Body.String())
		}
		if tc.status == 429 && rec.Header().Get("Retry-After") != "42" {
			t.Errorf("Retry-After %q", rec.Header().Get("Retry-After"))
		}
	}
}

func TestEmailFactorRoutes(t *testing.T) {
	t.Parallel()
	f := newFactorsFixture(t)

	// Without a recovery address an address is needed, checked before the
	// person is asked to verify.
	f.recovery = ""
	for _, body := range []string{`{"grant":"g1"}`, `{"grant":"g1","address":"bob@example.org"}`} {
		if status, answer := f.do("POST", "/api/v1/auth/factors/email", body); status != 422 || answer["error"] != "invalid_address" {
			t.Fatalf("%s: %d %v", body, status, answer)
		}
	}
	if len(f.grants) != 0 {
		t.Errorf("grants asked without a usable address: %v", f.grants)
	}
	f.recovery = "bob@example.net"

	if status, body := f.do("POST", "/api/v1/auth/factors/email", `{}`); status != 403 || body["error"] != "verification_required" {
		t.Fatalf("without a grant: %d %v", status, body)
	}
	// With one, an address sent is ignored.
	status, body := f.do("POST", "/api/v1/auth/factors/email", `{"grant":"g1","address":"carol@example.net"}`)
	if status != 200 || body["enrollToken"] != "et-email" || body["address"] != "b***@example.net" || len(body) != 2 {
		t.Fatalf("begin: %d %v", status, body)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-email","code":"000000"}`); status != 422 || body["error"] != "invalid_code" {
		t.Errorf("wrong code: %d %v", status, body)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/email/finish", `{"code":"654321"}`); status != 400 || body["field"] != "enrollToken" {
		t.Errorf("no enroll token: %d %v", status, body)
	}
	status, body = f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-email","code":" 654321 "}`)
	if status != 201 || body["factor"].(map[string]any)["type"] != "email" || body["factor"].(map[string]any)["name"] != "b***@example.net" {
		t.Fatalf("finish: %d %v", status, body)
	}
	if v, ok := body["recoveryCodes"]; !ok || v != nil {
		t.Errorf("recoveryCodes = %v (present %v), want null", v, ok)
	}
	// One per person; the factor lists as any other.
	if status, body := f.do("POST", "/api/v1/auth/factors/email", `{"grant":"g1"}`); status != 409 || body["error"] != "exists" {
		t.Errorf("a second: %d %v", status, body)
	}
	status, body = f.do("GET", "/api/v1/auth/factors", "")
	if factors := body["factors"].([]any); status != 200 || len(factors) != 1 || factors[0].(map[string]any)["type"] != "email" {
		t.Errorf("list: %d %v", status, body)
	}
	want := []string{" two_factor_on", "g1 two_factor_on", "g1 two_factor_manage"}
	if !reflect.DeepEqual(f.grants, want) {
		t.Errorf("grants %v, want %v", f.grants, want)
	}
	if calls := strings.Join(f.service.calls, "\n"); !strings.Contains(calls, "email bob@example.net") {
		t.Errorf("calls %v", f.service.calls)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{&identity.TooManyCodesError{RetryAfter: time.Minute}, 429, "too_many_attempts"},
		{fmt.Errorf("x: %w", identity.ErrInvalidAddress), 422, "invalid_address"},
	} {
		f := newFactorsFixture(t)
		f.setup = true
		f.service.err = tc.err
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "https://mail.example.org/api/v1/auth/factors/email", strings.NewReader(`{}`))
		f.h.ServeHTTP(rec, req.WithContext(withUserContext(req.Context(), auth.User{ID: "u1"})))
		if rec.Code != tc.status || factorBody(t, rec)["error"] != tc.code {
			t.Errorf("%v: %d %s", tc.err, rec.Code, rec.Body.String())
		}
		if tc.status == 429 && rec.Header().Get("Retry-After") != "60" {
			t.Errorf("Retry-After %q", rec.Header().Get("Retry-After"))
		}
	}
}

func TestResetAndRecoveryAddressRefusalsForTheEmailFactor(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		ResetPasswordFunc: func(req auth.PasswordReset) error { return auth.ErrResetNeedsAdministrator },
		ChangeRecoveryAddressFunc: func(string, auth.TwoFactorProof, string) error {
			return auth.ErrLastFactor
		},
	}
	rec := httptest.NewRecorder()
	NewAccountRecoveryHandlers(svc, true, nil, nil, nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/password/reset",
		strings.NewReader(`{"token":"t","newPassword":"a long new password","code":""}`)))
	if rec.Code != http.StatusConflict || factorBody(t, rec)["error"] != "reset_needs_administrator" {
		t.Errorf("reset: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	withTestUser(NewAccountAccessHandlers(svc), auth.User{ID: "user-1"}).ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/recovery-address",
		strings.NewReader(`{"grant":"g1","address":"bob@example.net"}`)))
	if rec.Code != http.StatusConflict || factorBody(t, rec)["error"] != "last_factor" {
		t.Errorf("recovery address: %d %s", rec.Code, rec.Body.String())
	}
}

// A person without a recovery address, setting up their first factor, gets
// the code at the address they give, which then becomes their recovery
// address.
func TestEmailFactorAtANewAddress(t *testing.T) {
	t.Parallel()
	f := newFactorsFixture(t)
	f.setup, f.recovery = true, ""

	status, body := f.do("POST", "/api/v1/auth/factors/email", `{"address":"carol@example.net"}`)
	if status != 200 || body["address"] != "c***@example.net" {
		t.Fatalf("begin: %d %v", status, body)
	}
	if calls := strings.Join(f.service.calls, "\n"); !strings.Contains(calls, "email carol@example.net") {
		t.Errorf("calls %v", f.service.calls)
	}
	// Only the enroll token begin gave works.
	if status, body := f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-other","code":"654321"}`); status != 400 || body["field"] != "enrollToken" {
		t.Errorf("another enroll token: %d %v", status, body)
	}
	if status, _ := f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-email","code":"000000"}`); status != 422 || len(f.adopted) != 0 {
		t.Errorf("wrong code: %d, adopted %v", status, f.adopted)
	}
	if status, body := f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-email","code":"654321"}`); status != 201 {
		t.Fatalf("finish: %d %v", status, body)
	}
	if !reflect.DeepEqual(f.adopted, []string{"carol@example.net"}) {
		t.Errorf("adopted %v", f.adopted)
	}
	if len(f.grants) != 0 {
		t.Errorf("grants asked during setup: %v", f.grants)
	}
	// The enroll token is used up.
	if status, _ := f.do("POST", "/api/v1/auth/factors/email/finish", `{"enrollToken":"et-email","code":"654321"}`); status != 400 {
		t.Errorf("finish again: %d", status)
	}
}

func TestEmailEnrollmentsBelongToTheirPerson(t *testing.T) {
	t.Parallel()
	var e emailEnrollments
	now := time.Now()
	e.add("et", emailEnrollment{userID: "u1", address: "carol@example.net", expires: now.Add(time.Minute)}, now)
	if _, ok := e.get("et", "u2", now); ok {
		t.Error("another person's enroll token works")
	}
	if _, ok := e.get("et", "u1", now.Add(2*time.Minute)); ok {
		t.Error("an expired enroll token works")
	}
	if en, ok := e.get("et", "u1", now); !ok || en.address != "carol@example.net" {
		t.Errorf("get = %+v, %v", en, ok)
	}
}
