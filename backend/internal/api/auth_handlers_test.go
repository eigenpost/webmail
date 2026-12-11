package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// fakeAuthService is a test double implementing auth.Service, used by
// auth_handlers_test.go and auth_middleware_test.go. Each
// *Func field, when non-nil, backs the corresponding method; calling a
// method whose Func is unset panics, surfacing accidental/unexpected
// invocations, mirroring fakeEngine/fakeSender/fakeManager's convention in
// this package's other handler test files.
type fakeAuthService struct {
	PasswordChangedAtValue      *time.Time
	AcceptInvitationFunc        func(token, password string) (auth.LoginResult, error)
	SetPasswordLinkAddressFunc  func(token string, clientIP netip.Addr) (string, error)
	SetPasswordFromLinkFunc     func(req auth.SetPassword) error
	RecoveryAddressFunc         func(userID string) (auth.RecoveryAddressState, error)
	ChangeRecoveryAddressFunc   func(userID string, proof auth.TwoFactorProof, address string) error
	ConfirmRecoveryAddressFunc  func(token string) error
	RequestPasswordResetFunc    func(email string) error
	ResetPasswordFunc           func(req auth.PasswordReset) error
	ResetAvailable              bool
	PasswordChangeSupportedFunc func(userID string) (bool, error)
	ChangePasswordFunc          func(userID, keepSession string, change auth.PasswordChange) error
	LoginFunc                   func(req auth.LoginRequest) (auth.LoginResult, error)
	CompleteTwoFactorLoginFunc  func(pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error)
	// The second factor kept by the bundled server, and passkey sign-in.
	CompleteTwoFactorPasskeyFunc func(pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (auth.LoginResult, error)
	PasskeysOn                   bool
	PasskeyOptionsFunc           func(origin string) (auth.PasskeyChallenge, error)
	PasskeyLoginFunc             func(req auth.PasskeyLogin) (auth.LoginResult, error)
	SecondFactorAccountFunc      func(userID string) (auth.MailAccount, error)
	SecondFactorSetupFunc        func(userID string) (bool, error)
	SendTwoFactorEmailFunc       func(pendingLoginToken string, clientIP netip.Addr) error
	CompleteTwoFactorEmailFunc   func(pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error)
	EmailFactorAddressFunc       func(userID, requested string) (string, bool, error)
	AdoptRecoveryAddressFunc     func(userID, address string) error
	SignOutMailboxFunc           func(adminUserID, mailbox string) error
	LogoutFunc                   func(token string) error
	CurrentUserFunc              func(token string) (auth.User, error)
	GetUserFunc                  func(userID string) (auth.User, error)
	ListAccountsFunc             func(userID string) ([]auth.AccountSummary, error)
	AddAccountFunc               func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error)
	AddAccountByAddressFunc      func(userID, email, password string) (auth.AccountSummary, error)
	RemoveAccountFunc            func(userID string, accountID string) error
	UpdateCredentialsFunc        func(userID string, accountID string, cfg auth.AccountConfig) error
	EnrollTwoFactorFunc          func(userID string) (auth.TwoFactorEnrollment, error)
	VerifyFunc                   func(userID string, req auth.VerifyRequest) (string, error)
	VerifyPasskeyOptionsFunc     func(userID string, action auth.VerifyAction, origin string) (json.RawMessage, error)
	WithGrantFunc                func(userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error
	VerifyTwoFactorFunc          func(userID string, code string) ([]string, error)
	DisableTwoFactorFunc         func(userID string) error
	RegenerateRecoveryCodesFunc  func(userID string) ([]string, error)
	AdminDisableTwoFactorFunc    func(adminUserID, targetUserID string) error
	ListRecoveryActionsFunc      func(adminUserID string) ([]auth.RecoveryActionRecord, error)
	MintAccessTokenFunc          func(user auth.User) (string, time.Time, error)
	EndSessionsFunc              func(userID string) error
	ListUsersFunc                func(adminUserID string) ([]auth.UserSummary, error)
	SetAdministratorFunc         func(adminUserID, targetUserID string, administrator bool) (auth.User, error)
	SetSignatureDefaultsFunc     func(userID, accountID string, newID, replyID *string) (auth.AccountSummary, error)
	// NoPassword makes HasPassword answer false, as for a provider user.
	NoPassword               bool
	ProviderSignInFunc       func(p auth.ProviderLogin) (auth.LoginResult, error)
	AddProviderAccountFunc   func(userID string, p auth.ProviderLogin) (auth.AccountSummary, error)
	RenewProviderAccountFunc func(userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error)
	ListSignInsFunc          func(userID, currentSession string) ([]auth.SignIn, error)
	EndOtherSessionsFunc     func(userID, keepSession string) (int, error)
	ListSessionsFunc         func(userID, currentSession string) ([]auth.LiveSession, error)
	EndSessionFunc           func(userID, sessionID, currentSession string) error
	// TouchSessionFunc, when set, sees every session activity noted.
	TouchSessionFunc func(userID, token string)
}

func (f *fakeAuthService) ListSessions(ctx context.Context, userID, currentSession string) ([]auth.LiveSession, error) {
	if f.ListSessionsFunc != nil {
		return f.ListSessionsFunc(userID, currentSession)
	}
	panic("fakeAuthService: ListSessionsFunc not set")
}

func (f *fakeAuthService) EndSession(ctx context.Context, userID, sessionID, currentSession string) error {
	if f.EndSessionFunc != nil {
		return f.EndSessionFunc(userID, sessionID, currentSession)
	}
	panic("fakeAuthService: EndSessionFunc not set")
}

func (f *fakeAuthService) TouchSession(ctx context.Context, userID, token string) {
	if f.TouchSessionFunc != nil {
		f.TouchSessionFunc(userID, token)
	}
}

func (f *fakeAuthService) ListSignIns(ctx context.Context, userID, currentSession string) ([]auth.SignIn, error) {
	if f.ListSignInsFunc != nil {
		return f.ListSignInsFunc(userID, currentSession)
	}
	panic("fakeAuthService: ListSignInsFunc not set")
}

func (f *fakeAuthService) EndOtherSessions(ctx context.Context, userID, keepSession string) (int, error) {
	if f.EndOtherSessionsFunc != nil {
		return f.EndOtherSessionsFunc(userID, keepSession)
	}
	panic("fakeAuthService: EndOtherSessionsFunc not set")
}

func (f *fakeAuthService) HasPassword(ctx context.Context, userID string) (bool, error) {
	return !f.NoPassword, nil
}

func (f *fakeAuthService) ProviderSignIn(ctx context.Context, p auth.ProviderLogin) (auth.LoginResult, error) {
	if f.ProviderSignInFunc != nil {
		return f.ProviderSignInFunc(p)
	}
	panic("fakeAuthService: ProviderSignInFunc not set")
}

func (f *fakeAuthService) AddProviderAccount(ctx context.Context, userID string, p auth.ProviderLogin) (auth.AccountSummary, error) {
	if f.AddProviderAccountFunc != nil {
		return f.AddProviderAccountFunc(userID, p)
	}
	panic("fakeAuthService: AddProviderAccountFunc not set")
}

func (f *fakeAuthService) RenewProviderAccount(ctx context.Context, userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error) {
	if f.RenewProviderAccountFunc != nil {
		return f.RenewProviderAccountFunc(userID, accountID, p, switching)
	}
	panic("fakeAuthService: RenewProviderAccountFunc not set")
}

func (f *fakeAuthService) Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	if f.LoginFunc != nil {
		return f.LoginFunc(req)
	}
	panic("fakeAuthService: LoginFunc not set")
}

func (f *fakeAuthService) CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorLoginFunc != nil {
		return f.CompleteTwoFactorLoginFunc(pendingLoginToken, code, clientIP)
	}
	panic("fakeAuthService: CompleteTwoFactorLoginFunc not set")
}

func (f *fakeAuthService) Logout(ctx context.Context, token string) error {
	if f.LogoutFunc != nil {
		return f.LogoutFunc(token)
	}
	panic("fakeAuthService: LogoutFunc not set")
}

func (f *fakeAuthService) CurrentUser(ctx context.Context, token string) (auth.User, error) {
	if f.CurrentUserFunc != nil {
		return f.CurrentUserFunc(token)
	}
	panic("fakeAuthService: CurrentUserFunc not set")
}

func (f *fakeAuthService) GetUser(ctx context.Context, userID string) (auth.User, error) {
	if f.GetUserFunc != nil {
		return f.GetUserFunc(userID)
	}
	panic("fakeAuthService: GetUserFunc not set")
}

func (f *fakeAuthService) SetAccountSignatureDefaults(ctx context.Context, userID string, accountID string, newID *string, replyID *string) (auth.AccountSummary, error) {
	if f.SetSignatureDefaultsFunc != nil {
		return f.SetSignatureDefaultsFunc(userID, accountID, newID, replyID)
	}
	return auth.AccountSummary{}, errors.New("fakeAuthService: SetAccountSignatureDefaults not set")
}

func (f *fakeAuthService) ListAccounts(ctx context.Context, userID string) ([]auth.AccountSummary, error) {
	if f.ListAccountsFunc != nil {
		return f.ListAccountsFunc(userID)
	}
	panic("fakeAuthService: ListAccountsFunc not set")
}

func (f *fakeAuthService) AddAccount(ctx context.Context, userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
	if f.AddAccountFunc != nil {
		return f.AddAccountFunc(userID, cfg)
	}
	panic("fakeAuthService: AddAccountFunc not set")
}

func (f *fakeAuthService) AddAccountByAddress(ctx context.Context, userID, email, password string) (auth.AccountSummary, error) {
	if f.AddAccountByAddressFunc != nil {
		return f.AddAccountByAddressFunc(userID, email, password)
	}
	panic("fakeAuthService: AddAccountByAddressFunc not set")
}

func (f *fakeAuthService) RemoveAccount(ctx context.Context, userID string, accountID string) error {
	if f.RemoveAccountFunc != nil {
		return f.RemoveAccountFunc(userID, accountID)
	}
	panic("fakeAuthService: RemoveAccountFunc not set")
}

func (f *fakeAuthService) UpdateCredentials(ctx context.Context, userID string, accountID string, cfg auth.AccountConfig) error {
	if f.UpdateCredentialsFunc != nil {
		return f.UpdateCredentialsFunc(userID, accountID, cfg)
	}
	panic("fakeAuthService: UpdateCredentialsFunc not set")
}

func (f *fakeAuthService) ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error {
	panic("fakeAuthService: ChangeMailPassword not set")
}

func (f *fakeAuthService) EnrollTwoFactor(ctx context.Context, userID string, _ auth.TwoFactorProof) (auth.TwoFactorEnrollment, error) {
	if f.EnrollTwoFactorFunc != nil {
		return f.EnrollTwoFactorFunc(userID)
	}
	panic("fakeAuthService: EnrollTwoFactorFunc not set")
}

func (f *fakeAuthService) VerifyTwoFactor(ctx context.Context, userID string, code string) ([]string, error) {
	if f.VerifyTwoFactorFunc != nil {
		return f.VerifyTwoFactorFunc(userID, code)
	}
	panic("fakeAuthService: VerifyTwoFactorFunc not set")
}

func (f *fakeAuthService) RecoveryAddress(ctx context.Context, userID string) (auth.RecoveryAddressState, error) {
	if f.RecoveryAddressFunc != nil {
		return f.RecoveryAddressFunc(userID)
	}
	panic("fakeAuthService: RecoveryAddressFunc not set")
}

func (f *fakeAuthService) ChangeRecoveryAddress(ctx context.Context, userID string, proof auth.TwoFactorProof, address string) error {
	if f.ChangeRecoveryAddressFunc != nil {
		return f.ChangeRecoveryAddressFunc(userID, proof, address)
	}
	panic("fakeAuthService: ChangeRecoveryAddressFunc not set")
}

func (f *fakeAuthService) ConfirmRecoveryAddress(ctx context.Context, token string, _ auth.TwoFactorProof) error {
	if f.ConfirmRecoveryAddressFunc != nil {
		return f.ConfirmRecoveryAddressFunc(token)
	}
	panic("fakeAuthService: ConfirmRecoveryAddressFunc not set")
}

func (f *fakeAuthService) PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error) {
	return f.PasswordChangedAtValue, nil
}

func (f *fakeAuthService) PasswordResetAvailable() bool { return f.ResetAvailable }

func (f *fakeAuthService) VerificationOptions(ctx context.Context, userID string, action auth.VerifyAction) (auth.VerifyOptions, error) {
	panic("fakeAuthService: VerificationOptions not set")
}

func (f *fakeAuthService) SendVerificationCode(ctx context.Context, userID string, _ netip.Addr) error {
	panic("fakeAuthService: SendVerificationCode not set")
}

func (f *fakeAuthService) Verify(ctx context.Context, userID string, req auth.VerifyRequest) (string, error) {
	if f.VerifyFunc != nil {
		return f.VerifyFunc(userID, req)
	}
	panic("fakeAuthService: Verify not set")
}

func (f *fakeAuthService) VerifyPasskeyOptions(ctx context.Context, userID string, action auth.VerifyAction, origin string) (json.RawMessage, error) {
	if f.VerifyPasskeyOptionsFunc != nil {
		return f.VerifyPasskeyOptionsFunc(userID, action, origin)
	}
	panic("fakeAuthService: VerifyPasskeyOptions not set")
}

func (f *fakeAuthService) WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error {
	if f.WithGrantFunc != nil {
		return f.WithGrantFunc(userID, token, action, do)
	}
	panic("fakeAuthService: WithGrant not set")
}

func (f *fakeAuthService) InvitationsAvailable(ctx context.Context, by auth.Inviter) (bool, error) {
	panic("fakeAuthService: InvitationsAvailable not set")
}

func (f *fakeAuthService) RequireAdministrator(ctx context.Context, userID string) error {
	panic("fakeAuthService: RequireAdministrator not set")
}

func (f *fakeAuthService) TestSystemMail(ctx context.Context, adminID string, mailer auth.SystemMailer) error {
	panic("fakeAuthService: TestSystemMail not set")
}

func (f *fakeAuthService) LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error) {
	panic("fakeAuthService: LastAdministratorMailbox not set")
}

func (f *fakeAuthService) CreateInvitation(ctx context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error) {
	panic("fakeAuthService: CreateInvitation not set")
}

func (f *fakeAuthService) ListInvitations(ctx context.Context, by auth.Inviter) ([]auth.Invitation, error) {
	panic("fakeAuthService: ListInvitations not set")
}

func (f *fakeAuthService) ResendInvitation(ctx context.Context, by auth.Inviter, id string) error {
	panic("fakeAuthService: ResendInvitation not set")
}

func (f *fakeAuthService) CancelInvitation(ctx context.Context, by auth.Inviter, id string) error {
	panic("fakeAuthService: CancelInvitation not set")
}

func (f *fakeAuthService) BeginHandoff(ctx context.Context, userID string) (string, error) {
	panic("fakeAuthService: BeginHandoff not expected")
}

func (f *fakeAuthService) RedeemHandoff(ctx context.Context, token string, _ netip.Addr) (auth.LoginResult, error) {
	panic("fakeAuthService: RedeemHandoff not expected")
}

func (f *fakeAuthService) AcceptInvitation(ctx context.Context, token, password string, _ netip.Addr) (auth.LoginResult, error) {
	if f.AcceptInvitationFunc != nil {
		return f.AcceptInvitationFunc(token, password)
	}
	panic("fakeAuthService: AcceptInvitationFunc not set")
}

func (f *fakeAuthService) RequestPasswordReset(ctx context.Context, email string, _ netip.Addr) error {
	if f.RequestPasswordResetFunc != nil {
		return f.RequestPasswordResetFunc(email)
	}
	panic("fakeAuthService: RequestPasswordResetFunc not set")
}

func (f *fakeAuthService) ResetPassword(ctx context.Context, req auth.PasswordReset) error {
	if f.ResetPasswordFunc != nil {
		return f.ResetPasswordFunc(req)
	}
	panic("fakeAuthService: ResetPasswordFunc not set")
}

func (f *fakeAuthService) PasswordChangeSupported(ctx context.Context, userID string) (bool, error) {
	if f.PasswordChangeSupportedFunc != nil {
		return f.PasswordChangeSupportedFunc(userID)
	}
	panic("fakeAuthService: PasswordChangeSupportedFunc not set")
}

func (f *fakeAuthService) ChangePassword(ctx context.Context, userID, keepSession string, change auth.PasswordChange) error {
	if f.ChangePasswordFunc != nil {
		return f.ChangePasswordFunc(userID, keepSession, change)
	}
	panic("fakeAuthService: ChangePasswordFunc not set")
}

func (f *fakeAuthService) DisableTwoFactor(ctx context.Context, userID string, _ auth.TwoFactorProof) error {
	if f.DisableTwoFactorFunc != nil {
		return f.DisableTwoFactorFunc(userID)
	}
	panic("fakeAuthService: DisableTwoFactorFunc not set")
}

func (f *fakeAuthService) RegenerateRecoveryCodes(ctx context.Context, userID string, _ auth.TwoFactorProof) ([]string, error) {
	if f.RegenerateRecoveryCodesFunc != nil {
		return f.RegenerateRecoveryCodesFunc(userID)
	}
	panic("fakeAuthService: RegenerateRecoveryCodesFunc not set")
}

func (f *fakeAuthService) AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error {
	if f.AdminDisableTwoFactorFunc != nil {
		return f.AdminDisableTwoFactorFunc(adminUserID, targetUserID)
	}
	panic("fakeAuthService: AdminDisableTwoFactorFunc not set")
}

func (f *fakeAuthService) ListRecoveryActions(ctx context.Context, adminUserID string) ([]auth.RecoveryActionRecord, error) {
	if f.ListRecoveryActionsFunc != nil {
		return f.ListRecoveryActionsFunc(adminUserID)
	}
	panic("fakeAuthService: ListRecoveryActionsFunc not set")
}

func (f *fakeAuthService) MintAccessToken(ctx context.Context, user auth.User) (string, time.Time, error) {
	if f.MintAccessTokenFunc != nil {
		return f.MintAccessTokenFunc(user)
	}
	panic("fakeAuthService: MintAccessTokenFunc not set")
}

func (f *fakeAuthService) EndSessions(ctx context.Context, userID string) error {
	if f.EndSessionsFunc != nil {
		return f.EndSessionsFunc(userID)
	}
	panic("fakeAuthService: EndSessionsFunc not set")
}

func (f *fakeAuthService) ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error) {
	if f.ListUsersFunc != nil {
		return f.ListUsersFunc(adminUserID)
	}
	panic("fakeAuthService: ListUsersFunc not set")
}

func (f *fakeAuthService) SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (auth.User, error) {
	if f.SetAdministratorFunc != nil {
		return f.SetAdministratorFunc(adminUserID, targetUserID, administrator)
	}
	panic("fakeAuthService: SetAdministratorFunc not set")
}

func (f *fakeAuthService) SendSetPasswordLink(ctx context.Context, adminUserID, mailbox, sendTo string) error {
	panic("fakeAuthService: SendSetPasswordLink not expected")
}

func (f *fakeAuthService) SetPasswordLinksAvailable(mailbox string) bool {
	panic("fakeAuthService: SetPasswordLinksAvailable not expected")
}

func (f *fakeAuthService) SetPasswordLinkAddress(ctx context.Context, token string, clientIP netip.Addr) (string, error) {
	if f.SetPasswordLinkAddressFunc != nil {
		return f.SetPasswordLinkAddressFunc(token, clientIP)
	}
	panic("fakeAuthService: SetPasswordLinkAddressFunc not set")
}

func (f *fakeAuthService) SetPasswordFromLink(ctx context.Context, req auth.SetPassword) error {
	if f.SetPasswordFromLinkFunc != nil {
		return f.SetPasswordFromLinkFunc(req)
	}
	panic("fakeAuthService: SetPasswordFromLinkFunc not set")
}

func (f *fakeAuthService) CompleteTwoFactorPasskey(ctx context.Context, pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorPasskeyFunc != nil {
		return f.CompleteTwoFactorPasskeyFunc(pendingLoginToken, assertion, clientIP)
	}
	panic("fakeAuthService: CompleteTwoFactorPasskeyFunc not set")
}

func (f *fakeAuthService) PasskeysAvailable() bool { return f.PasskeysOn }

func (f *fakeAuthService) SendTwoFactorEmail(ctx context.Context, pendingLoginToken string, clientIP netip.Addr) error {
	if f.SendTwoFactorEmailFunc != nil {
		return f.SendTwoFactorEmailFunc(pendingLoginToken, clientIP)
	}
	panic("fakeAuthService: SendTwoFactorEmailFunc not set")
}

func (f *fakeAuthService) CompleteTwoFactorEmail(ctx context.Context, pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorEmailFunc != nil {
		return f.CompleteTwoFactorEmailFunc(pendingLoginToken, code, clientIP)
	}
	panic("fakeAuthService: CompleteTwoFactorEmailFunc not set")
}

func (f *fakeAuthService) EmailFactorAddress(ctx context.Context, userID, requested string) (string, bool, error) {
	if f.EmailFactorAddressFunc != nil {
		return f.EmailFactorAddressFunc(userID, requested)
	}
	panic("fakeAuthService: EmailFactorAddressFunc not set")
}

func (f *fakeAuthService) AdoptRecoveryAddress(ctx context.Context, userID, address string) error {
	if f.AdoptRecoveryAddressFunc != nil {
		return f.AdoptRecoveryAddressFunc(userID, address)
	}
	panic("fakeAuthService: AdoptRecoveryAddressFunc not set")
}

func (f *fakeAuthService) PasskeyOptions(ctx context.Context, origin string) (auth.PasskeyChallenge, error) {
	if f.PasskeyOptionsFunc != nil {
		return f.PasskeyOptionsFunc(origin)
	}
	panic("fakeAuthService: PasskeyOptionsFunc not set")
}

func (f *fakeAuthService) PasskeyLogin(ctx context.Context, req auth.PasskeyLogin) (auth.LoginResult, error) {
	if f.PasskeyLoginFunc != nil {
		return f.PasskeyLoginFunc(req)
	}
	panic("fakeAuthService: PasskeyLoginFunc not set")
}

func (f *fakeAuthService) SecondFactorAccount(ctx context.Context, userID string) (auth.MailAccount, error) {
	if f.SecondFactorAccountFunc != nil {
		return f.SecondFactorAccountFunc(userID)
	}
	panic("fakeAuthService: SecondFactorAccountFunc not set")
}

func (f *fakeAuthService) SecondFactorSetup(ctx context.Context, userID string) (bool, error) {
	if f.SecondFactorSetupFunc != nil {
		return f.SecondFactorSetupFunc(userID)
	}
	panic("fakeAuthService: SecondFactorSetupFunc not set")
}

func (f *fakeAuthService) SignOutMailbox(ctx context.Context, adminUserID, mailbox string) error {
	if f.SignOutMailboxFunc != nil {
		return f.SignOutMailboxFunc(adminUserID, mailbox)
	}
	panic("fakeAuthService: SignOutMailboxFunc not set")
}

var _ auth.Service = (*fakeAuthService)(nil)

func loginRequestJSON() string {
	return `{"email": "alice@example.com", "password": "hunter2"}`
}

func TestHandleLogin_OK_SetsSessionCookie(t *testing.T) {
	t.Parallel()
	expires := time.Now().Add(time.Hour)
	svc := &fakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			if req.Email != "alice@example.com" || req.Password != "hunter2" {
				t.Errorf("Login got req = %+v, unexpected", req)
			}
			return auth.LoginResult{Session: auth.Session{
				Token:     "sesstoken",
				UserID:    "user-1",
				ExpiresAt: expires,
			}}, nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Status string `json:"status"`
		UserID string `json:"userId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Status != "ok" || body.UserID != "user-1" {
		t.Fatalf("body = %+v, want status=ok userId=user-1", body)
	}

	res := rec.Result()
	var found *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "imapio_session" {
			found = c
		}
	}
	if found == nil {
		t.Fatalf("expected a session cookie to be set")
	}
	if found.Value != "sesstoken" {
		t.Errorf("cookie value = %q, want %q", found.Value, "sesstoken")
	}
	if !found.HttpOnly || !found.Secure {
		t.Errorf("cookie must be HttpOnly and Secure")
	}
}

func TestHandleLogin_TwoFactorRequired_NoCookieSet(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, &auth.ErrTwoFactorRequired{PendingLoginToken: "pending-token-123"}
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Status            string `json:"status"`
		PendingLoginToken string `json:"pendingLoginToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Status != "two_factor_required" || body.PendingLoginToken != "pending-token-123" {
		t.Fatalf("body = %+v, want status=two_factor_required pendingLoginToken=pending-token-123", body)
	}

	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("expected no cookie to be set when 2FA is required")
	}
}

func TestHandleLogin_InvalidCredentials(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, auth.ErrInvalidCredentials
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_credentials" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_credentials")
	}
}

func TestHandleLogin_IMAPUnavailable(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "imap_unavailable" {
		t.Errorf("error code = %q, want %q", body.Error, "imap_unavailable")
	}
}

// TestHandleLogin_RejectsOtherFields: the body is {email, password} only;
// the removed server fields, or any
// other field, are a malformed request and never reach the service.
func TestHandleLogin_RejectsOtherFields(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{"old body", `{"imapHost":"imap.example.com","imapPort":993,"imapTlsMode":"tls","imapUsername":"alice@example.com","imapPassword":"hunter2"}`},
		{"new body plus a server field", `{"email":"alice@example.com","password":"hunter2","imapHost":"imap.example.org"}`},
		{"unknown field", `{"email":"alice@example.com","password":"hunter2","remember":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeAuthService{} // LoginFunc unset: must not be called.
			handler := NewAuthHandlers(svc, true)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			var body apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != "invalid_request" {
				t.Errorf("error code = %q, want invalid_request", body.Error)
			}
		})
	}
}

func TestHandleLogout_NoContent_ClearsCookie(t *testing.T) {
	t.Parallel()
	var gotToken string
	svc := &fakeAuthService{
		LogoutFunc: func(token string) error {
			gotToken = token
			return nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: "imapio_session", Value: "sesstoken"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if gotToken != "sesstoken" {
		t.Errorf("Logout got token = %q, want %q", gotToken, "sesstoken")
	}

	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "imapio_session" {
			cleared = c
		}
	}
	if cleared == nil {
		t.Fatalf("expected the session cookie to be cleared")
	}
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Errorf("cleared cookie = %+v, want empty value and negative MaxAge", cleared)
	}
}

func TestHandleLogout_Idempotent_NoCookiePresent(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		LogoutFunc: func(token string) error {
			t.Fatalf("Logout should not be called when no session cookie is present")
			return nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

func TestHandleGetSession_OK(t *testing.T) {
	t.Parallel()
	expires := time.Now().Add(auth.AccessTokenTTL)
	svc := &fakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			if token != "sesstoken" {
				t.Errorf("CurrentUser got token = %q, want %q", token, "sesstoken")
			}
			return auth.User{ID: "user-1", IsAdministrator: true, TwoFactorEnabled: true}, nil
		},
		MintAccessTokenFunc: func(user auth.User) (string, time.Time, error) {
			if user.ID != "user-1" {
				t.Errorf("MintAccessToken got user.ID = %q, want %q", user.ID, "user-1")
			}
			return "fresh-access-token", expires, nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "imapio_session", Value: "sesstoken"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		UserID               string `json:"userId"`
		IsAdministrator      bool   `json:"isAdministrator"`
		TwoFactorEnabled     bool   `json:"twoFactorEnabled"`
		AccessToken          string `json:"accessToken"`
		AccessTokenExpiresAt string `json:"accessTokenExpiresAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.UserID != "user-1" || !body.IsAdministrator || !body.TwoFactorEnabled {
		t.Fatalf("body = %+v, unexpected", body)
	}
	if body.AccessToken != "fresh-access-token" {
		t.Errorf("accessToken = %q, want %q", body.AccessToken, "fresh-access-token")
	}
	if body.AccessTokenExpiresAt == "" {
		t.Errorf("expected a non-empty accessTokenExpiresAt")
	}
}

func TestHandleGetSession_Unauthenticated_NoCookie(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "unauthenticated" {
		t.Errorf("error code = %q, want %q", body.Error, "unauthenticated")
	}
}

func TestHandleGetSession_Unauthenticated_InvalidSession(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			return auth.User{}, auth.ErrUnauthenticated
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "imapio_session", Value: "bogus"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}
