package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// clientIP is the visitor in these tests.
var clientIP = netip.MustParseAddr("203.0.113.7")

// serverFactorFixture is the identity fixture with bob's mailbox asking for
// the mail server's own second factor; the right authenticator code is
// 123456, the right recovery code ABCDEFGHIJKLMNOP, the right passkey
// {"id":"good"} from https://mail.example.org.
func serverFactorFixture(t *testing.T) (*identityFixture, *[]identity.FactorRequest) {
	t.Helper()
	f := newIdentityFixture(t)
	f.id.needFactor = map[string]bool{"bob@example.org": true}
	var asked []identity.FactorRequest
	f.id.factorGrant = func(req identity.FactorRequest) (identity.Grant, error) {
		asked = append(asked, req)
		if req.FactorToken != "ft-bob@example.org" {
			return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrCredentials)
		}
		right := (req.Method == identity.MethodTOTP && req.Code == "123456") ||
			(req.Method == identity.MethodRecovery && req.Code == "ABCDEFGHIJKLMNOP") ||
			(req.Method == identity.MethodPasskey && string(req.Assertion) == `{"id":"good"}` && req.Origin == "https://mail.example.org")
		if !right {
			return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrFactor)
		}
		return f.id.grantFor("bob@example.org"), nil
	}
	return f, &asked
}

func TestServerFactorSignIn(t *testing.T) {
	f, asked := serverFactorFixture(t)
	ctx := context.Background()

	_, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1", Origin: "https://mail.example.org"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("Login: err = %v, want two-factor required", err)
	}
	if strings.Join(need.Factors, ",") != "totp,passkey,recovery" || !strings.Contains(string(need.Passkey), `"rpId":"mail.example.org"`) {
		t.Fatalf("asked for %v with options %s", need.Factors, need.Passkey)
	}
	if strings.Contains(need.PendingLoginToken, "ft-") {
		t.Fatal("the mail server's factor token reached the client")
	}
	// Nothing is stored until the factor is right.
	if _, err := f.store.FindUserBySignInAddress(ctx, "bob@example.org"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("a user was stored before the factor: %v", err)
	}

	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, "000000", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong code: err = %v", err)
	}
	result, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, " 123456 ", clientIP)
	if err != nil {
		t.Fatalf("right code: %v", err)
	}
	if result.Session.Token == "" || result.AccessToken == "" || result.SetupRequired {
		t.Fatalf("result = %+v", result)
	}
	if got := (*asked)[1]; got.Method != identity.MethodTOTP || got.Origin != "https://mail.example.org" || got.ClientIP != clientIP {
		t.Errorf("factor grant asked %+v", got)
	}
	f.assertSession(t, f.primary(t, result.Session.UserID), "sid-1")
	// The pending sign-in is used up.
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, "123456", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("used again: err = %v", err)
	}
}

func TestServerFactorRecoveryCodeAndPasskey(t *testing.T) {
	for _, tc := range []struct {
		name     string
		complete func(svc *service, token string) (LoginResult, error)
		method   string
	}{
		{"recovery code", func(svc *service, token string) (LoginResult, error) {
			return svc.CompleteTwoFactorLogin(context.Background(), token, "abcdefghijklmnop", clientIP)
		}, identity.MethodRecovery},
		{"passkey", func(svc *service, token string) (LoginResult, error) {
			return svc.CompleteTwoFactorPasskey(context.Background(), token, json.RawMessage(`{"id":"good"}`), clientIP)
		}, identity.MethodPasskey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, asked := serverFactorFixture(t)
			_, err := f.svc.Login(context.Background(), LoginRequest{Email: "bob@example.org", Password: "Bob-password-1", Origin: "https://mail.example.org"})
			var need *ErrTwoFactorRequired
			if !errors.As(err, &need) {
				t.Fatalf("Login: %v", err)
			}
			// The fake takes recovery codes in capitals only, as the person
			// may type them otherwise: the code goes as typed, the server
			// compares it its own way.
			if tc.method == identity.MethodRecovery {
				f.id.factorGrant = func(req identity.FactorRequest) (identity.Grant, error) {
					*asked = append(*asked, req)
					if req.Method != identity.MethodRecovery || !strings.EqualFold(req.Code, "ABCDEFGHIJKLMNOP") {
						return identity.Grant{}, identity.ErrFactor
					}
					return f.id.grantFor("bob@example.org"), nil
				}
			}
			if _, err := tc.complete(f.svc, need.PendingLoginToken); err != nil {
				t.Fatalf("complete: %v", err)
			}
			if got := (*asked)[len(*asked)-1].Method; got != tc.method {
				t.Errorf("method %q, want %q", got, tc.method)
			}
		})
	}
}

func TestServerFactorEndedByTheServer(t *testing.T) {
	f, _ := serverFactorFixture(t)
	ctx := context.Background()
	_, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("Login: %v", err)
	}
	if need.Passkey != nil {
		t.Errorf("passkey options without a page: %s", need.Passkey)
	}
	// After five wrong codes the server ends the factor token: the pending
	// sign-in ends here too.
	f.id.factorGrant = func(req identity.FactorRequest) (identity.Grant, error) {
		return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrCredentials)
	}
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, "123456", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("ended token: err = %v", err)
	}
	if _, ok := f.svc.lookupPendingLogin(need.PendingLoginToken); ok {
		t.Error("the pending sign-in outlived the server's factor token")
	}
}

func TestServerFactorLimitCancelsThePendingSignIn(t *testing.T) {
	f, _ := serverFactorFixture(t)
	ctx := context.Background()
	_, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("Login: %v", err)
	}
	f.id.factorGrant = func(req identity.FactorRequest) (identity.Grant, error) {
		return identity.Grant{}, &identity.TooManyAttemptsError{RetryAfter: time.Minute}
	}
	var tooMany *ErrTooManyAttempts
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, "123456", clientIP); !errors.As(err, &tooMany) {
		t.Fatalf("err = %v, want too many attempts", err)
	}
	if _, ok := f.svc.lookupPendingLogin(need.PendingLoginToken); ok {
		t.Error("the pending sign-in outlived the limit")
	}
}

func TestSetupRequiredAtSignIn(t *testing.T) {
	f := newIdentityFixture(t)
	f.id.setupFor = map[string]bool{"bob@example.org": true}
	ctx := context.Background()

	result, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !result.SetupRequired {
		t.Fatal("SetupRequired is false for a domain requiring a factor")
	}
	claims, err := f.svc.tokens.VerifyAccessToken(result.AccessToken, time.Now())
	if err != nil || !claims.SecondFactorSetup {
		t.Fatalf("claims = %+v, %v; want setup", claims, err)
	}
	user, err := f.svc.CurrentUser(ctx, result.Session.Token)
	if err != nil || !user.SecondFactorSetup {
		t.Fatalf("CurrentUser = %+v, %v; want setup", user, err)
	}
	if setup, err := f.svc.SecondFactorSetup(ctx, user.ID); err != nil || !setup {
		t.Fatalf("SecondFactorSetup = %v, %v", setup, err)
	}

	// Once a factor is added the account's token no longer carries setup;
	// the session mints a token without it.
	account := f.primary(t, user.ID)
	f.id.mu.Lock()
	f.id.setup[account.ID] = false
	f.id.mu.Unlock()
	user, err = f.svc.CurrentUser(ctx, result.Session.Token)
	if err != nil || user.SecondFactorSetup {
		t.Fatalf("after a factor: CurrentUser = %+v, %v", user, err)
	}
	token, _, err := f.svc.MintAccessToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if claims, err := f.svc.tokens.VerifyAccessToken(token, time.Now()); err != nil || claims.SecondFactorSetup {
		t.Fatalf("after a factor: claims = %+v, %v", claims, err)
	}
}

// webmailTwoFactor gives userID Eigenpost's own authenticator and recovery
// codes, the last used, and returns the secret.
func webmailTwoFactor(t *testing.T, f *identityFixture, userID string) (string, []string) {
	t.Helper()
	ctx := context.Background()
	secret, _, err := GenerateTOTPSecret("bob@example.org")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := f.svc.keys.Seal([]byte(secret), TOTPSecretColumn.AD(userID))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertTwoFactorCredential(ctx, TwoFactorCredential{UserID: userID, TOTPSecretEncrypted: sealed}); err != nil {
		t.Fatal(err)
	}
	codes := []string{"AAAABBBBCCCCDDDD", "EEEEFFFFGGGGHHHH", "IIIIJJJJKKKKLLLL"}
	var rows []RecoveryCode
	for _, c := range codes {
		rows = append(rows, RecoveryCode{UserID: userID, CodeHash: HashRecoveryCode(c)})
	}
	if err := f.store.ReplaceRecoveryCodes(ctx, userID, rows); err != nil {
		t.Fatal(err)
	}
	stored, err := f.store.ListRecoveryCodes(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, rc := range stored {
		if VerifyRecoveryCode(codes[2], rc.CodeHash) {
			if err := f.store.ConsumeRecoveryCode(ctx, userID, rc.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	var unused []string
	for _, c := range codes[:2] {
		unused = append(unused, hex.EncodeToString(HashRecoveryCode(c)))
	}
	return secret, unused
}

func TestTwoFactorMovesToTheMailServer(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	first, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := first.Session.UserID
	secret, unused := webmailTwoFactor(t, f, userID)

	// The mail server has no factor yet: Eigenpost's own is asked, once
	// more, then moves over.
	_, err = f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) || strings.Join(need.Factors, ",") != "totp,recovery" || need.Passkey != nil {
		t.Fatalf("Login: err = %v (%+v)", err, need)
	}
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, code, clientIP); err != nil {
		t.Fatalf("CompleteTwoFactorLogin: %v", err)
	}
	f.id.mu.Lock()
	imported := append([]importedFactor(nil), f.id.imported...)
	f.id.mu.Unlock()
	if len(imported) != 1 || imported[0].secret != secret || !slices.Equal(imported[0].hashes, unused) || imported[0].accountID != f.primary(t, userID).ID {
		t.Fatalf("imported %+v, want the secret and the unused codes %v", imported, unused)
	}
	if _, ok, err := f.store.GetTwoFactorCredential(ctx, userID); err != nil || ok {
		t.Errorf("Eigenpost still keeps the two-factor: %v, %v", ok, err)
	}
	// Eigenpost's own routes now belong to the mail server.
	if _, err := f.svc.EnrollTwoFactor(ctx, userID, TwoFactorProof{Password: "Bob-password-1"}); !errors.Is(err, ErrManagedByServer) {
		t.Errorf("EnrollTwoFactor: err = %v, want managed by server", err)
	}
	if err := f.svc.DisableTwoFactor(ctx, userID, TwoFactorProof{}); !errors.Is(err, ErrManagedByServer) {
		t.Errorf("DisableTwoFactor: err = %v, want managed by server", err)
	}
}

func TestTwoFactorMoveFailureNeverStopsTheSignIn(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	first, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := first.Session.UserID
	secret, _ := webmailTwoFactor(t, f, userID)
	f.id.importErr = fmt.Errorf("fake: %w", identity.ErrUnavailable)

	_, err = f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("Login: %v", err)
	}
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, code, clientIP); err != nil {
		t.Fatalf("a failed move stopped the sign-in: %v", err)
	}
	if _, ok, err := f.store.GetTwoFactorCredential(ctx, userID); err != nil || !ok {
		t.Errorf("Eigenpost's copy was deleted though the move failed: %v, %v", ok, err)
	}
}

func TestTwoFactorCopyDroppedWhenTheServerHasItsOwn(t *testing.T) {
	f, _ := serverFactorFixture(t)
	ctx := context.Background()
	f.id.needFactor = nil
	first, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := first.Session.UserID
	webmailTwoFactor(t, f, userID)
	f.id.needFactor = map[string]bool{"bob@example.org": true}
	f.id.importErr = fmt.Errorf("fake: %w", identity.ErrExists)

	_, err = f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) || !slices.Contains(need.Factors, "passkey") {
		t.Fatalf("Login: err = %v; want the server's factor", err)
	}
	if _, err := f.svc.CompleteTwoFactorLogin(ctx, need.PendingLoginToken, "123456", clientIP); err != nil {
		t.Fatalf("CompleteTwoFactorLogin: %v", err)
	}
	if _, ok, err := f.store.GetTwoFactorCredential(ctx, userID); err != nil || ok {
		t.Errorf("Eigenpost still keeps a copy the server doesn't need: %v, %v", ok, err)
	}
}

func TestPasskeySignInAlone(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	if !f.svc.PasskeysAvailable() {
		t.Fatal("passkeys off with an identity service")
	}
	challenge, err := f.svc.PasskeyOptions(ctx, "https://mail.example.org:8443")
	if err != nil || challenge.Token != "pk-token" {
		t.Fatalf("PasskeyOptions = %+v, %v", challenge, err)
	}
	if f.id.passkeyAsked[0] != "mail.example.org https://mail.example.org:8443" {
		t.Errorf("asked %v", f.id.passkeyAsked)
	}
	if _, err := f.svc.PasskeyOptions(ctx, "mail.example.org"); !errors.Is(err, ErrPasskeysOff) {
		t.Errorf("not an origin: err = %v", err)
	}

	if _, err := f.svc.PasskeyLogin(ctx, PasskeyLogin{Token: "pk-token", Passkey: json.RawMessage(`{"id":"bad"}`), Origin: "https://mail.example.org"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("refused passkey: err = %v", err)
	}
	f.id.passkeyGrant = func(req identity.PasskeyRequest) (identity.Grant, error) {
		if req.Token != "pk-token" || string(req.Assertion) != `{"id":"good"}` || req.Origin != "https://mail.example.org" {
			return identity.Grant{}, identity.ErrCredentials
		}
		return f.id.grantFor("bob@example.org"), nil
	}
	result, err := f.svc.PasskeyLogin(ctx, PasskeyLogin{Token: "pk-token", Passkey: json.RawMessage(`{"id":"good"}`), Origin: "https://mail.example.org", ClientIP: clientIP})
	if err != nil {
		t.Fatalf("PasskeyLogin: %v", err)
	}
	f.assertSession(t, f.primary(t, result.Session.UserID), "sid-1")

	// A mailbox the rules refuse is signed out at the server again.
	f.id.passkeyGrant = func(req identity.PasskeyRequest) (identity.Grant, error) {
		return f.id.grantFor("bob@example.net"), nil
	}
	if _, err := f.svc.PasskeyLogin(ctx, PasskeyLogin{Token: "pk-token", Passkey: json.RawMessage(`{"id":"good"}`), Origin: "https://mail.example.org"}); err == nil {
		t.Fatal("a mailbox off the bundled server signed in with a passkey")
	}
	if revoked := f.id.revokedSessions(); !slices.Contains(revoked, "sid-2") {
		t.Errorf("revoked %v; the refused passkey's session must end", revoked)
	}
}

func TestPasswordVerifiedAtTheIdentityService(t *testing.T) {
	f, _ := serverFactorFixture(t)
	ctx := context.Background()
	f.id.needFactor = nil
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	// With the factor required, IMAP refuses the password; the identity
	// service still says it is right.
	f.id.needFactor = map[string]bool{"bob@example.org": true}
	f.svc.connectIMAP = func(context.Context, imap.SessionConfig) error { return errors.New("factorrequired") }
	if _, err := f.svc.Verify(ctx, login.Session.UserID, VerifyRequest{Action: ActionTwoFactorOn, Method: MethodPassword, Secret: "Bob-password-1"}); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if _, err := f.svc.Verify(ctx, login.Session.UserID, VerifyRequest{Action: ActionTwoFactorOn, Method: MethodPassword, Secret: "Bob-wrong"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v", err)
	}
}

func TestVerifyWithTheServersFactors(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID

	// No factor yet: managing them offers nothing, turning one on the usual ways.
	if options, err := f.svc.VerificationOptions(ctx, userID, ActionTwoFactorManage); err != nil || len(options.Methods) != 0 {
		t.Fatalf("manage without factors = %+v, %v", options, err)
	}
	user, err := f.svc.CurrentUser(ctx, login.Session.Token)
	if err != nil || user.TwoFactorEnabled {
		t.Fatalf("CurrentUser without factors = %+v, %v", user, err)
	}

	f.id.mu.Lock()
	f.id.factors = identity.FactorList{Factors: []identity.Factor{{ID: 1, Type: "totp"}, {ID: 2, Type: "passkey"}}, RecoveryCodesLeft: 10}
	f.id.mu.Unlock()
	options, err := f.svc.VerificationOptions(ctx, userID, ActionTwoFactorManage)
	if err != nil || !slices.Equal(options.Methods, []VerifyMethod{MethodAuthenticator, MethodPasskey}) {
		t.Fatalf("manage = %+v, %v", options, err)
	}
	if options, _ := f.svc.VerificationOptions(ctx, userID, ActionChangePassword); !slices.Contains(options.Methods, MethodPasskey) || !slices.Contains(options.Methods, MethodPassword) {
		t.Errorf("change password = %v", options.Methods)
	}
	if user, err := f.svc.CurrentUser(ctx, login.Session.Token); err != nil || !user.TwoFactorEnabled {
		t.Errorf("CurrentUser with the server's factors: TwoFactorEnabled false (%v)", err)
	}

	// A code, checked by the mail server.
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodAuthenticator, Secret: "000000", ClientIP: clientIP}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: err = %v", err)
	}
	grant, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodAuthenticator, Secret: " 123456 ", ClientIP: clientIP})
	if err != nil || grant == "" {
		t.Fatalf("right code: %q, %v", grant, err)
	}
	if err := f.svc.WithGrant(ctx, userID, grant, ActionTwoFactorManage, func(context.Context) error { return nil }); err != nil {
		t.Errorf("the grant doesn't work: %v", err)
	}
	f.id.mu.Lock()
	last := f.id.checks[len(f.id.checks)-1]
	f.id.mu.Unlock()
	if last.Code != "123456" || last.ClientIP != clientIP {
		t.Errorf("check sent %+v", last)
	}
	var tooMany *ErrTooManyAttempts
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodAuthenticator, Secret: "429"}); !errors.As(err, &tooMany) || tooMany.RetryAfter != time.Minute {
		t.Errorf("limited at the server: err = %v", err)
	}

	// A passkey: started first, for this action only.
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodPasskey, Secret: `{"id":"good"}`}); !errors.Is(err, ErrPasskeyRefused) {
		t.Fatalf("passkey without a start: err = %v", err)
	}
	opts, err := f.svc.VerifyPasskeyOptions(ctx, userID, ActionTwoFactorManage, "https://mail.example.org")
	if err != nil || !strings.Contains(string(opts), `"rpId":"mail.example.org"`) {
		t.Fatalf("VerifyPasskeyOptions = %s, %v", opts, err)
	}
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPasskey, Secret: `{"id":"good"}`}); !errors.Is(err, ErrPasskeyRefused) {
		t.Errorf("passkey started for another action: err = %v", err)
	}
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodPasskey, Secret: `{"id":"bad"}`}); !errors.Is(err, ErrPasskeyRefused) {
		t.Fatalf("wrong passkey: err = %v", err)
	}
	// A wrong one may be tried again; the right one is used once.
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodPasskey, Secret: `{"id":"good"}`}); err != nil {
		t.Fatalf("right passkey: %v", err)
	}
	if _, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodPasskey, Secret: `{"id":"good"}`}); !errors.Is(err, ErrPasskeyRefused) {
		t.Errorf("passkey check used twice: err = %v", err)
	}
	if _, err := f.svc.VerifyPasskeyOptions(ctx, userID, ActionTwoFactorOn, "https://mail.example.org"); !errors.Is(err, ErrMethodNotAllowed) {
		t.Errorf("passkey for turning a factor on: err = %v", err)
	}

	// Without a passkey.
	f.id.mu.Lock()
	f.id.factors = identity.FactorList{Factors: []identity.Factor{{ID: 1, Type: "totp"}}}
	f.id.mu.Unlock()
	if _, err := f.svc.VerifyPasskeyOptions(ctx, userID, ActionTwoFactorManage, "https://mail.example.org"); !errors.Is(err, ErrNoPasskey) {
		t.Errorf("no passkey: err = %v", err)
	}
	if options, _ := f.svc.VerificationOptions(ctx, userID, ActionTwoFactorManage); !slices.Equal(options.Methods, []VerifyMethod{MethodAuthenticator}) {
		t.Errorf("manage with an authenticator alone = %v", options.Methods)
	}

	// The mail server unreachable: managing fails, other actions go on
	// without the factors.
	f.id.mu.Lock()
	f.id.listErr = identity.ErrUnavailable
	f.id.mu.Unlock()
	var unavailable *imap.ErrUnavailable
	if _, err := f.svc.VerificationOptions(ctx, userID, ActionTwoFactorManage); !errors.As(err, &unavailable) {
		t.Errorf("manage while unreachable: err = %v", err)
	}
	if options, err := f.svc.VerificationOptions(ctx, userID, ActionChangePassword); err != nil || !slices.Equal(options.Methods, []VerifyMethod{MethodPassword}) {
		t.Errorf("change password while unreachable = %+v, %v", options, err)
	}
}

func TestPasskeySignInRefusedOrigin(t *testing.T) {
	f := newIdentityFixture(t)
	f.id.passkeyOptionsErr = fmt.Errorf("fake: %w", identity.ErrInvalidRequest)
	if _, err := f.svc.PasskeyOptions(context.Background(), "https://elsewhere.example.net"); !errors.Is(err, ErrPasskeysOff) {
		t.Errorf("origin not the client's: err = %v, want ErrPasskeysOff", err)
	}
}
