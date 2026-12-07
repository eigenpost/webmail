package auth

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// googleLogin is a finished Google sign-in for address with a new grant.
func googleLogin(address string) ProviderLogin {
	return ProviderLogin{
		Kind: SignInGoogle, Address: address, RefreshToken: "refresh-new", AccessToken: "access-token",
		IMAP: ProviderServer{Host: "imap.gmail.com", Port: 993, TLSMode: imap.TLSModeTLS},
		SMTP: ProviderServer{Host: "smtp.gmail.com", Port: 465, TLSMode: imap.TLSModeTLS},
	}
}

// tokenConnect is an IMAP connect seam that accepts XOAUTH2 with token only,
// and any password sign-in, and counts the sign-ins.
func tokenConnect(token string, count *int) imapConnectFunc {
	return func(ctx context.Context, cfg imap.SessionConfig) error {
		*count++
		if cfg.Token == nil {
			return nil
		}
		if cfg.Secret != "" {
			return errors.New("a password with a token")
		}
		got, err := cfg.Token(ctx)
		if err != nil {
			return err
		}
		if got != token {
			return &imap.ErrReauthRequired{Err: errors.New("NO token refused")}
		}
		return nil
	}
}

func openGrant(t *testing.T, svc *service, a MailAccount) string {
	t.Helper()
	plain, err := svc.keys.Open(a.ProviderGrantEncrypted, ProviderGrantColumn.AD(a.ID))
	if err != nil {
		t.Fatalf("grant of %s: %v", a.ID, err)
	}
	return string(plain)
}

// The mailbox is proved against the fake IMAP server, with XOAUTH2 and the
// access token, before the User exists.
func TestProviderSignIn_NewUserAfterIMAPProof(t *testing.T) {
	srv := imaptest.NewServer(t)
	t.Cleanup(srv.Close)
	srv.SetToken("access-token")
	host, portText, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	svc, fs := newTestService(t, defaultIMAPConnect)
	ctx := context.Background()

	bad := googleLogin("Alice@Gmail.com")
	bad.IMAP = ProviderServer{Host: host, Port: port, TLSMode: imap.TLSModeNone}
	bad.AccessToken = "someone-elses-token"
	if _, err := svc.ProviderSignIn(ctx, bad); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("a token the mail server refuses: %v, want ErrInvalidCredentials", err)
	}
	if len(fs.users) != 0 {
		t.Fatal("a User was created before the mailbox was proved")
	}

	good := bad
	good.AccessToken = "access-token"
	result, err := svc.ProviderSignIn(ctx, good)
	if err != nil {
		t.Fatalf("ProviderSignIn: %v", err)
	}
	if result.Session.Token == "" || result.AccessToken == "" {
		t.Fatalf("no session: %+v", result)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	account, err := fs.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if account.SignInKind != SignInGoogle || account.IMAPUsername != "alice@gmail.com" || account.IMAPSecretEncrypted != nil ||
		account.SMTPSecretEncrypted != nil || *account.SMTPHost != "smtp.gmail.com" || *account.SMTPUsername != "alice@gmail.com" || account.SieveHost != nil {
		t.Fatalf("account = %+v", account)
	}
	if got := openGrant(t, svc, account); got != "refresh-new" {
		t.Fatalf("stored grant %q", got)
	}
	if has, err := svc.HasPassword(ctx, user.ID); err != nil || has {
		t.Fatalf("HasPassword = %v, %v; want false", has, err)
	}
}

func TestProviderSignIn_Refusals(t *testing.T) {
	ctx := context.Background()

	t.Run("no grant for a new user", func(t *testing.T) {
		n := 0
		svc, fs := newTestService(t, tokenConnect("access-token", &n))
		p := googleLogin("alice@gmail.com")
		p.RefreshToken = ""
		if _, err := svc.ProviderSignIn(ctx, p); !errors.Is(err, ErrProviderGrantNeeded) {
			t.Fatalf("err = %v, want ErrProviderGrantNeeded", err)
		}
		if len(fs.users) != 0 {
			t.Fatal("a User was created without a grant")
		}
	})

	t.Run("lists", func(t *testing.T) {
		n := 0
		svc, _ := newTestService(t, tokenConnect("access-token", &n))
		svc.access = signInLists(t, `signin: {block: ["alice@gmail.com"]}`)
		if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
		if n != 0 {
			t.Fatal("the mail server was asked for a refused address")
		}
	})

	t.Run("wrong address", func(t *testing.T) {
		n := 0
		svc, _ := newTestService(t, tokenConnect("access-token", &n))
		WithSignInAddresses(func(domain string) string {
			if domain == "gmail.com" {
				return "https://mail.example.com"
			}
			return ""
		})(svc)
		p := googleLogin("alice@gmail.com")
		p.Host = "mail.example.net"
		var wrong *ErrWrongAddress
		if _, err := svc.ProviderSignIn(ctx, p); !errors.As(err, &wrong) || wrong.SignInAt != "https://mail.example.com" {
			t.Fatalf("err = %v, want ErrWrongAddress", err)
		}
		if n != 0 {
			t.Fatal("the mail server was asked before the address was checked")
		}
	})

	t.Run("in the domain's signInAt", func(t *testing.T) {
		n := 0
		svc, _ := newTestService(t, tokenConnect("access-token", &n))
		WithSignInAddresses(func(string) string { return "https://mail.example.com" })(svc)
		WithSignInAlsoAt(func(domain string) []string {
			if domain == "gmail.com" {
				return []string{"https://mail.example.net"}
			}
			return nil
		})(svc)
		p := googleLogin("alice@gmail.com")
		p.Host = "mail.example.net"
		if _, err := svc.ProviderSignIn(ctx, p); err != nil {
			t.Fatalf("err = %v, want it to sign in", err)
		}
	})

	t.Run("mail server unreachable", func(t *testing.T) {
		svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error {
			return &imap.ErrUnavailable{Err: errors.New("dial: refused")}
		})
		var unavailable *imap.ErrUnavailable
		if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); !errors.As(err, &unavailable) {
			t.Fatalf("err = %v, want *imap.ErrUnavailable", err)
		}
	})

	t.Run("limit", func(t *testing.T) {
		n := 0
		svc, _ := newTestService(t, tokenConnect("access-token", &n))
		WithLimits(config.Limits{SignIn: config.Limit{Attempts: 2, Window: 60e9}, TwoFactor: config.Limit{Attempts: 2, Window: 60e9}})(svc)
		p := googleLogin("alice@gmail.com")
		p.AccessToken = "wrong"
		for range 2 {
			if _, err := svc.ProviderSignIn(ctx, p); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v", err)
			}
		}
		var tooMany *ErrTooManyAttempts
		if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); !errors.As(err, &tooMany) {
			t.Fatalf("third: %v, want ErrTooManyAttempts", err)
		}
	})
}

func TestProviderSignIn_ExistingUser(t *testing.T) {
	ctx := context.Background()
	n := 0
	svc, fs := newTestService(t, tokenConnect("access-token", &n))
	if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); err != nil {
		t.Fatal(err)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	primary := func() MailAccount {
		a, err := fs.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	// Signing in again without a new grant keeps the stored one.
	again := googleLogin("alice@gmail.com")
	again.RefreshToken = ""
	if _, err := svc.ProviderSignIn(ctx, again); err != nil {
		t.Fatalf("again without a grant: %v", err)
	}
	if got := openGrant(t, svc, primary()); got != "refresh-new" {
		t.Fatalf("grant %q after a sign-in without one", got)
	}

	// Withdrawn: without a new grant it can't sign in; with one it works again.
	if err := fs.SetMailAccountCredentialStatus(ctx, user.ID, user.PrimaryAccountID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ProviderSignIn(ctx, again); !errors.Is(err, ErrProviderGrantNeeded) {
		t.Fatalf("withdrawn, no grant: %v, want ErrProviderGrantNeeded", err)
	}
	renewed := googleLogin("alice@gmail.com")
	renewed.RefreshToken = "refresh-second"
	if _, err := svc.ProviderSignIn(ctx, renewed); err != nil {
		t.Fatal(err)
	}
	if a := primary(); a.CredentialStatus != CredentialStatusOK || openGrant(t, svc, a) != "refresh-second" {
		t.Fatalf("after a new grant: status %q", a.CredentialStatus)
	}

	// A password sign-in isn't tried for a provider user.
	before := n
	if _, err := svc.Login(ctx, LoginRequest{Email: "alice@gmail.com", Password: "hunter2"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("password sign-in: %v, want ErrInvalidCredentials", err)
	}
	if n != before {
		t.Fatal("a password was sent to the provider's server")
	}
}

func TestProviderSignIn_TwoFactor(t *testing.T) {
	ctx := context.Background()
	n := 0
	svc, fs := newTestService(t, tokenConnect("access-token", &n))
	if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); err != nil {
		t.Fatal(err)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.UpsertTwoFactorCredential(ctx, TwoFactorCredential{UserID: user.ID, TOTPSecretEncrypted: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	var twoFactor *ErrTwoFactorRequired
	if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); !errors.As(err, &twoFactor) || twoFactor.PendingLoginToken == "" {
		t.Fatalf("err = %v, want ErrTwoFactorRequired", err)
	}
}

func TestAddProviderAccount(t *testing.T) {
	ctx := context.Background()
	n := 0
	svc, fs := newTestService(t, tokenConnect("access-token", &n))
	if _, err := svc.Login(ctx, sampleLoginRequest()); err != nil {
		t.Fatal(err)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}

	summary, err := svc.AddProviderAccount(ctx, user.ID, googleLogin("Bob@Gmail.com"))
	if err != nil {
		t.Fatalf("AddProviderAccount: %v", err)
	}
	if summary.SignIn != SignInGoogle || summary.IMAPUsername != "bob@gmail.com" || summary.IsPrimary {
		t.Fatalf("summary = %+v", summary)
	}
	if _, err := svc.AddProviderAccount(ctx, user.ID, googleLogin("bob@gmail.com")); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("again: %v, want ErrAccountExists", err)
	}
	if _, err := svc.AddProviderAccount(ctx, user.ID, googleLogin("alice@example.com")); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("the primary's address: %v, want ErrAccountExists", err)
	}
	refused := googleLogin("carol@gmail.com")
	refused.AccessToken = "wrong"
	if _, err := svc.AddProviderAccount(ctx, user.ID, refused); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("refused token: %v", err)
	}
	noGrant := googleLogin("carol@gmail.com")
	noGrant.RefreshToken = ""
	if _, err := svc.AddProviderAccount(ctx, user.ID, noGrant); !errors.Is(err, ErrProviderGrantNeeded) {
		t.Fatalf("no grant: %v", err)
	}
	svc.access = signInLists(t, `addAccount: {block: ["dave@gmail.com"]}`)
	if _, err := svc.AddProviderAccount(ctx, user.ID, googleLogin("dave@gmail.com")); !errors.Is(err, ErrAccountNotAllowed) {
		t.Fatalf("lists: %v", err)
	}
	accounts, err := fs.ListMailAccounts(ctx, user.ID)
	if err != nil || len(accounts) != 2 {
		t.Fatalf("%d accounts, %v; want the primary and bob's", len(accounts), err)
	}
}

func TestRenewProviderAccount(t *testing.T) {
	ctx := context.Background()
	n := 0
	svc, fs := newTestService(t, tokenConnect("access-token", &n))
	if _, err := svc.Login(ctx, sampleLoginRequest()); err != nil {
		t.Fatal(err)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	google, err := svc.AddProviderAccount(ctx, user.ID, googleLogin("bob@gmail.com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.SetMailAccountCredentialStatus(ctx, user.ID, google.ID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatal(err)
	}

	// Reauth: only the same address at the same provider.
	if _, err := svc.RenewProviderAccount(ctx, user.ID, google.ID, googleLogin("carol@gmail.com"), false); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("another address: %v, want ErrAccountMismatch", err)
	}
	ms := googleLogin("bob@gmail.com")
	ms.Kind = SignInMicrosoft
	if _, err := svc.RenewProviderAccount(ctx, user.ID, google.ID, ms, false); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("another provider: %v, want ErrAccountMismatch", err)
	}
	renewed := googleLogin("bob@gmail.com")
	renewed.RefreshToken = "refresh-again"
	summary, err := svc.RenewProviderAccount(ctx, user.ID, google.ID, renewed, false)
	if err != nil {
		t.Fatalf("reauth: %v", err)
	}
	stored, err := fs.GetMailAccount(ctx, user.ID, google.ID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CredentialStatus != CredentialStatusOK || openGrant(t, svc, stored) != "refresh-again" {
		t.Fatalf("after reauth: %+v", summary)
	}
	if stored.ProviderScopes != "" {
		t.Errorf("scopes = %q, want none from a grant that named none", stored.ProviderScopes)
	}
	// Allowing calendar access replaces the grant, and its scopes with it.
	withCalendar := googleLogin("bob@gmail.com")
	withCalendar.RefreshToken = "refresh-calendar"
	withCalendar.Scopes = "openid https://mail.google.com/ https://www.googleapis.com/auth/calendar"
	if _, err := svc.RenewProviderAccount(ctx, user.ID, google.ID, withCalendar, false); err != nil {
		t.Fatalf("calendar access: %v", err)
	}
	if stored, err = fs.GetMailAccount(ctx, user.ID, google.ID); err != nil || stored.ProviderScopes != withCalendar.Scopes || openGrant(t, svc, stored) != "refresh-calendar" {
		t.Fatalf("after calendar access: %+v, %v", stored, err)
	}

	// Switch: a Gmail password account becomes a Google account; its
	// passwords go.
	smtpHost, smtpPort, smtpTLS, username := "smtp.gmail.com", 465, imap.TLSModeTLS, "dave@gmail.com"
	password, err := fs.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: user.ID, IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: "dave@gmail.com",
		IMAPSecretEncrypted: []byte{1}, SMTPHost: &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &username, SMTPSecretEncrypted: []byte{2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RenewProviderAccount(ctx, user.ID, password.ID, googleLogin("dave@gmail.com"), false); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("reauth of a password account: %v, want ErrAccountMismatch", err)
	}
	if _, err := svc.RenewProviderAccount(ctx, user.ID, google.ID, googleLogin("bob@gmail.com"), true); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("switching a provider account: %v, want ErrAccountMismatch", err)
	}
	// The primary account is at another server: it can't switch.
	if _, err := svc.RenewProviderAccount(ctx, user.ID, user.PrimaryAccountID, googleLogin("alice@example.com"), true); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("switching an account at another server: %v, want ErrAccountMismatch", err)
	}
	summary, err = svc.RenewProviderAccount(ctx, user.ID, password.ID, googleLogin("Dave@gmail.com"), true)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	moved, err := fs.GetMailAccount(ctx, user.ID, password.ID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.SignIn != SignInGoogle || moved.IMAPSecretEncrypted != nil || moved.SMTPSecretEncrypted != nil || openGrant(t, svc, moved) != "refresh-new" {
		t.Fatalf("after switch: %+v", moved)
	}
	if _, err := svc.RenewProviderAccount(ctx, user.ID, "no-such-account", googleLogin("dave@gmail.com"), false); !errors.Is(err, ErrMailAccountNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}

// A provider account has no password: the routes that set one refuse
// before anything else, and Sieve isn't looked for.
func TestProviderAccounts_NoPassword(t *testing.T) {
	ctx := context.Background()
	n := 0
	svc, fs := newTestService(t, tokenConnect("access-token", &n))
	if _, err := svc.ProviderSignIn(ctx, googleLogin("alice@gmail.com")); err != nil {
		t.Fatal(err)
	}
	user, err := fs.FindUserBySignInAddress(ctx, "alice@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	before := n
	if err := svc.ChangeMailPassword(ctx, user.ID, user.PrimaryAccountID, "hunter2"); !errors.Is(err, ErrProviderAccount) {
		t.Fatalf("ChangeMailPassword: %v", err)
	}
	if err := svc.UpdateCredentials(ctx, user.ID, user.PrimaryAccountID, AccountConfig{IMAP: IMAPConnectionConfig{Secret: "hunter2"}}); !errors.Is(err, ErrProviderAccount) {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	if n != before {
		t.Fatal("a password was tried for a provider account")
	}
	if err := svc.ChangePassword(ctx, user.ID, "", PasswordChange{New: "x"}); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("ChangePassword: %v", err)
	}
	svc.mailer = &fakeMailer{}
	if _, err := svc.RecoveryAddress(ctx, user.ID); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("RecoveryAddress: %v", err)
	}
	account, err := fs.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := (&SieveFinder{}).Fill(ctx, account, "alice@gmail.com"); ok {
		t.Fatal("Sieve settings were found for a provider account")
	}
}
