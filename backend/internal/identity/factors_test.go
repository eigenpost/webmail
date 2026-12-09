package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/proxyproto"
)

func TestPasswordGrantAsksForTheFactor(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	f.withFactor["alice@example.org"] = true
	ctx := context.Background()

	_, err := c.PasswordGrant(ctx, PasswordRequest{Username: "alice@example.org", Password: "correct horse", RPID: "mail.example.org", Origin: "https://mail.example.org"})
	var need *FactorRequiredError
	if !errors.As(err, &need) {
		t.Fatalf("err = %v, want factor required", err)
	}
	if need.FactorToken == "" || strings.Join(need.Factors, ",") != "totp,passkey,recovery" || !strings.Contains(string(need.PasskeyOptions), `"rpId":"mail.example.org"`) {
		t.Fatalf("factor required = %+v %s", need, need.PasskeyOptions)
	}
	if form := f.lastForm(); form["rp_id"] != "mail.example.org" || form["origin"] != "https://mail.example.org" {
		t.Errorf("password grant sent %v", form)
	}
	// A stored password traded where nobody can give the factor reads as a
	// sign-in to make again.
	if !errors.Is(err, ErrInvalidGrant) {
		t.Error("factor required doesn't unwrap to ErrInvalidGrant")
	}

	// Without a page, no passkey options are asked for or given.
	_, err = c.PasswordGrant(ctx, PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if !errors.As(err, &need) || need.PasskeyOptions != nil {
		t.Fatalf("without a page: err = %v, options %s", err, need.PasskeyOptions)
	}
	if form := f.lastForm(); form["rp_id"] != "" || form["origin"] != "" {
		t.Errorf("password grant without a page sent %v", form)
	}
	// A wrong password is still a wrong password.
	if _, err := c.PasswordGrant(ctx, PasswordRequest{Username: "alice@example.org", Password: "wrong"}); !errors.Is(err, ErrCredentials) || errors.As(err, &need) {
		t.Errorf("wrong password: err = %v", err)
	}
}

func factorToken(t *testing.T, c *Client) string {
	t.Helper()
	_, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse", RPID: "mail.example.org", Origin: "https://mail.example.org"})
	var need *FactorRequiredError
	if !errors.As(err, &need) {
		t.Fatalf("err = %v, want factor required", err)
	}
	return need.FactorToken
}

func TestFactorGrant(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	f.withFactor["alice@example.org"] = true
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		req  FactorRequest
	}{
		{"authenticator", FactorRequest{Method: MethodTOTP, Code: "123456"}},
		{"recovery code", FactorRequest{Method: MethodRecovery, Code: "ABCDEFGHIJKLMNOP"}},
		{"passkey", FactorRequest{Method: MethodPasskey, Assertion: json.RawMessage(`{"id":"good"}`), Origin: "https://mail.example.org"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.FactorToken = factorToken(t, c)
			g, err := c.FactorGrant(ctx, tc.req)
			if err != nil || g.AccessToken == "" || g.Email != "alice@example.org" {
				t.Fatalf("FactorGrant = %+v, %v", g, err)
			}
			// Once only.
			if _, err := c.FactorGrant(ctx, tc.req); !errors.Is(err, ErrCredentials) {
				t.Errorf("used again: err = %v, want ErrCredentials", err)
			}
		})
	}

	// A wrong code keeps the token, until the fifth ends it.
	token := factorToken(t, c)
	for i := range 5 {
		if _, err := c.FactorGrant(ctx, FactorRequest{FactorToken: token, Method: MethodTOTP, Code: "000000"}); !errors.Is(err, ErrFactor) {
			t.Fatalf("wrong code %d: err = %v, want ErrFactor", i+1, err)
		}
	}
	if _, err := c.FactorGrant(ctx, FactorRequest{FactorToken: token, Method: MethodTOTP, Code: "123456"}); !errors.Is(err, ErrCredentials) || errors.Is(err, ErrFactor) {
		t.Errorf("after five wrong codes: err = %v, want ErrCredentials", err)
	}
	if _, err := c.FactorGrant(ctx, FactorRequest{FactorToken: "ft_unknown", Method: "sms", Code: "1"}); !errors.Is(err, ErrFactor) {
		t.Errorf("unknown method: err = %v", err)
	}
}

func TestPasskeySignIn(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	ctx := context.Background()

	challenge, err := c.PasskeyOptions(ctx, "mail.example.org", "https://mail.example.org")
	if err != nil || challenge.Token != "pk_1" || !strings.Contains(string(challenge.Options), `"challenge":"xyz"`) {
		t.Fatalf("PasskeyOptions = %+v, %v", challenge, err)
	}
	g, err := c.PasskeyGrant(ctx, PasskeyRequest{Token: challenge.Token, Assertion: json.RawMessage(`{"id":"good"}`), Origin: "https://mail.example.org", UserAgent: "TestBrowser"})
	if err != nil || g.Email != "alice@example.org" {
		t.Fatalf("PasskeyGrant = %+v, %v", g, err)
	}
	if form := f.lastForm(); form["grant_type"] != "passkey" || form["user_agent"] != "TestBrowser" || form["origin"] != "https://mail.example.org" {
		t.Errorf("passkey grant sent %v", form)
	}
	if _, err := c.PasskeyGrant(ctx, PasskeyRequest{Token: challenge.Token, Assertion: json.RawMessage(`{"id":"bad"}`), Origin: "https://mail.example.org"}); !errors.Is(err, ErrCredentials) {
		t.Errorf("refused passkey: err = %v, want ErrCredentials", err)
	}
	if _, err := c.PasskeyOptions(ctx, "", ""); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("an origin not the client's: err = %v, want ErrInvalidRequest", err)
	}
}

func TestFactorEndpoints(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	g, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, token := context.Background(), g.AccessToken

	list, err := c.ListFactors(ctx, token)
	if err != nil || len(list.Factors) != 0 || list.RecoveryCodesLeft != 7 {
		t.Fatalf("ListFactors = %+v, %v", list, err)
	}
	e, err := c.BeginTOTP(ctx, token)
	if err != nil || e.EnrollToken != "et_1" || e.Secret == "" || !strings.HasPrefix(e.URI, "otpauth://") {
		t.Fatalf("BeginTOTP = %+v, %v", e, err)
	}
	if _, _, err := c.FinishTOTP(ctx, token, e.EnrollToken, "000000", "Phone"); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("wrong code: err = %v, want ErrInvalidCode", err)
	}
	if _, _, err := c.FinishTOTP(ctx, token, "et_old", "123456", "Phone"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("unknown enroll token: err = %v, want ErrInvalidRequest", err)
	}
	factor, codes, err := c.FinishTOTP(ctx, token, e.EnrollToken, "123456", "Phone")
	if err != nil || factor.ID != 1 || factor.Type != "totp" || factor.Name != "Phone" || factor.Created.IsZero() || !factor.LastUsed.IsZero() || len(codes) != 1 {
		t.Fatalf("FinishTOTP = %+v %v, %v", factor, codes, err)
	}
	if _, codes, err := c.FinishTOTP(ctx, token, e.EnrollToken, "123456", "Tablet"); err != nil || codes != nil {
		t.Errorf("second factor: codes %v, %v; want none", codes, err)
	}

	p, err := c.BeginPasskey(ctx, token, "mail.example.org", "https://mail.example.org")
	if err != nil || p.EnrollToken != "et_2" || !strings.Contains(string(p.Options), "mail.example.org") {
		t.Fatalf("BeginPasskey = %+v, %v", p, err)
	}
	if _, _, err := c.FinishPasskey(ctx, token, p.EnrollToken, json.RawMessage(`{"id":"broken"}`), "https://mail.example.org", "Key"); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("refused passkey: err = %v, want ErrInvalidCredential", err)
	}
	pk, _, err := c.FinishPasskey(ctx, token, p.EnrollToken, json.RawMessage(`{"id":"new"}`), "https://mail.example.org", "Key")
	if err != nil || pk.Type != "passkey" || pk.LastUsed.IsZero() {
		t.Fatalf("FinishPasskey = %+v, %v", pk, err)
	}

	if err := c.RemoveFactor(ctx, token, 1); !errors.Is(err, ErrLastFactor) {
		t.Errorf("RemoveFactor: err = %v, want ErrLastFactor", err)
	}
	if codes, err := c.RegenerateRecoveryCodes(ctx, token); err != nil || len(codes) != 2 {
		t.Errorf("RegenerateRecoveryCodes = %v, %v", codes, err)
	}
	if err := c.ImportFactor(ctx, token, "JBSWY3DPEHPK3PXP", []string{"aa", "bb"}); !errors.Is(err, ErrExists) {
		t.Errorf("import into an account with factors: err = %v, want ErrExists", err)
	}
}

func TestFactorEndpointRefusals(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusForbidden, `{"error":"setup_required"}`, ErrSetupRequired},
		{http.StatusForbidden, `{"error":"factor_required"}`, ErrFactorNeeded},
		{http.StatusUnauthorized, `{"error":"invalid_token"}`, ErrInvalidToken},
		{http.StatusUnauthorized, `{"error":"invalid_client"}`, ErrInvalidClient},
		{http.StatusNotFound, `{"error":"not_found"}`, ErrNotFound},
		{http.StatusInternalServerError, `{"error":"server_error"}`, ErrUnavailable},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			if _, err := w.Write([]byte(tc.body)); err != nil {
				t.Errorf("writing the answer: %v", err)
			}
		}))
		c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ListFactors(context.Background(), "jwt.x"); !errors.Is(err, tc.want) {
			t.Errorf("%d %s: err = %v, want %v", tc.status, tc.body, err, tc.want)
		}
		srv.Close()
	}
}

func TestTokensKeepTheSetupStateUntilAFactorIsAdded(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	f.setupFor["alice@example.org"] = true
	g, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil || !g.Setup {
		t.Fatalf("grant = %+v, %v; want setup", g, err)
	}
	store := &memoryStore{held: Held{RefreshToken: g.RefreshToken, SessionID: g.SessionID}}
	tokens := NewTokens(c, store)
	tokens.Keep("a1", g)
	ctx := context.Background()

	if setup, err := tokens.SetupRequired(ctx, "u1", "a1"); err != nil || !setup {
		t.Fatalf("SetupRequired = %v, %v; want true", setup, err)
	}
	e, err := tokens.BeginTOTP(ctx, "u1", "a1")
	if err != nil {
		t.Fatal(err)
	}
	refreshes := f.refreshCount()
	if _, codes, err := tokens.FinishTOTP(ctx, "u1", "a1", e.EnrollToken, "123456", "Phone"); err != nil || len(codes) == 0 {
		t.Fatalf("FinishTOTP = %v, %v", codes, err)
	}
	// The first factor renews the token, which no longer carries setup.
	if setup, err := tokens.SetupRequired(ctx, "u1", "a1"); err != nil || setup {
		t.Fatalf("after the first factor: SetupRequired = %v, %v; want false", setup, err)
	}
	if f.refreshCount() != refreshes+1 {
		t.Errorf("refreshes %d, want one more than %d", f.refreshCount(), refreshes)
	}
}

func TestRenewDuringARenewalSpendsTheRefreshTokenOnce(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	tokens := NewTokens(c, store)
	ctx := context.Background()
	if _, err := tokens.Token(ctx, "u1", "a1"); err != nil {
		t.Fatal(err)
	}
	tokens.Renew("a1")

	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i == 10 {
				tokens.Renew("a1")
			}
			_, errs[i] = tokens.Token(ctx, "u1", "a1")
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Token %d: %v", i, err)
		}
	}
	// A reused refresh token would have ended the session.
	if f.ended(store.get().SessionID) {
		t.Fatal("the session ended: a refresh token was spent twice")
	}
}

func TestImportFactor(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	tokens := NewTokens(c, store)
	hashes := []string{"e7e8b89c2721d290cc5f55425491ecd6831355e91063f20b39c22f9ec6a71f91", "00ff"}
	if err := tokens.ImportFactor(context.Background(), "u1", "a1", "JBSWY3DPEHPK3PXP", hashes); err != nil {
		t.Fatalf("ImportFactor: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.imports) != 1 || f.imports[0]["totp_secret"] != "JBSWY3DPEHPK3PXP" || f.imports[0]["recovery_hashes"] != strings.Join(hashes, ",") {
		t.Errorf("imported %v", f.imports)
	}
}

func TestVerifyFactor(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	visitor := netip.MustParseAddr("203.0.113.9")
	tokens := NewTokens(c, store, WithVisitor(func(ctx context.Context) (netip.Addr, string) { return visitor, "TestBrowser" }))
	ctx := context.Background()

	if _, err := tokens.BeginVerify(ctx, "u1", "a1", "mail.example.org", "https://mail.example.org"); !errors.Is(err, ErrNoPasskey) {
		t.Fatalf("without a passkey: err = %v, want ErrNoPasskey", err)
	}
	f.mu.Lock()
	f.factors["alice@example.org"] = []map[string]any{{"id": 1, "type": "passkey", "name": "Key", "created": "2026-12-01T10:00:00Z", "lastUsed": nil}}
	f.mu.Unlock()
	challenge, err := tokens.BeginVerify(ctx, "u1", "a1", "mail.example.org", "https://mail.example.org")
	if err != nil || challenge.Token != "vt_1" || !strings.Contains(string(challenge.Options), `"rpId":"mail.example.org"`) {
		t.Fatalf("BeginVerify = %+v, %v", challenge, err)
	}

	if err := tokens.VerifyFactor(ctx, "u1", "a1", FactorCheck{Code: "123456"}); err != nil {
		t.Fatalf("right code: %v", err)
	}
	if err := tokens.VerifyFactor(ctx, "u1", "a1", FactorCheck{Code: "000000"}); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("wrong code: err = %v, want ErrInvalidCode", err)
	}
	if err := tokens.VerifyFactor(ctx, "u1", "a1", FactorCheck{VerifyToken: "vt_1", Assertion: json.RawMessage(`{"id":"good"}`), Origin: "https://mail.example.org"}); err != nil {
		t.Fatalf("right passkey: %v", err)
	}
	if err := tokens.VerifyFactor(ctx, "u1", "a1", FactorCheck{VerifyToken: "vt_1", Assertion: json.RawMessage(`{"id":"bad"}`), Origin: "https://mail.example.org"}); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("wrong passkey: err = %v, want ErrInvalidCredential", err)
	}
	var tooMany *TooManyAttemptsError
	if err := tokens.VerifyFactor(ctx, "u1", "a1", FactorCheck{Code: "429"}); !errors.As(err, &tooMany) || tooMany.RetryAfter != time.Minute {
		t.Errorf("limited: err = %v, want too many attempts for a minute", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	first, passkey := f.verifies[0], f.verifies[2]
	if first["code"] != "123456" || first["client_ip"] != "203.0.113.9" || first["verify_token"] != "" {
		t.Errorf("code check sent %v", first)
	}
	if passkey["code"] != "" || passkey["verify_token"] != "vt_1" || passkey["origin"] != "https://mail.example.org" {
		t.Errorf("passkey check sent %v", passkey)
	}
}

// Account calls made for a visitor carry their address, so the mail server's
// records and alerts name where the person is, not this server; work with no
// visitor sends none.
func TestAccountCallsNameTheVisitor(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	g, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	visitor := proxyproto.WithClient(context.Background(), netip.MustParseAddr("203.0.113.9"))
	if _, err := c.BeginTOTP(visitor, g.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListFactors(context.Background(), g.AccessToken); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.factorCalls) != 2 || f.factorCalls[0]["client_ip"] != "203.0.113.9" || f.factorCalls[1]["client_ip"] != "" {
		t.Fatalf("factor calls sent %v", f.factorCalls)
	}
}
