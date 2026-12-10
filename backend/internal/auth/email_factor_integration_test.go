//go:build integration

package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// The email factor on a real mox with its identity service: a person without
// a recovery address adds it at an address they type, proves it with the code
// mailed there, and that address becomes their recovery address; the next
// sign-in asks for a code by email, refuses a wrong one and takes the right
// one; and a password reset is left to an administrator, since its link and
// the codes go to the same inbox. The codes are read from that inbox, a
// mailbox of its own on the same server.
func TestEmailFactor_Integration(t *testing.T) {
	identityURL := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_URL")
	clientID := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT")
	secret := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET")
	if identityURL == "" || clientID == "" || secret == "" {
		t.Skip("EIGENPOST_TEST_MOX_IDENTITY_URL, _CLIENT and _SECRET not set (make test-integration sets them, see compose.test.yaml)")
	}
	server := moxtest.Real(t)
	ctx := context.Background()
	moxClient, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	domain := moxtest.Unique("e") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := moxClient.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// Optional, so the password signs in before any factor is added.
	if err := moxClient.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	address, codesAddress := "frank@"+domain, "codes@"+domain
	const password, codesPassword, chosen = "Frank-password-one-1", "Codes-password-one-1", "Frank-password-two-2"
	if err := moxClient.CreateMailbox(ctx, address, password); err != nil {
		t.Fatal(err)
	}
	if err := moxClient.CreateMailbox(ctx, codesAddress, codesPassword); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, step := range []func() error{
			func() error { return moxClient.AccountRemove(ctx, address) },
			func() error { return moxClient.AccountRemove(ctx, codesAddress) },
			func() error { return moxClient.AddressRemove(ctx, "postmaster@"+domain) },
			func() error { return moxClient.DomainRemove(ctx, domain) },
			func() error { return moxClient.AccountRemove(ctx, postmaster) },
		} {
			if err := step(); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	inbox := &codeInbox{server: server, user: codesAddress, pass: codesPassword}

	svc, store, mailer := bundledMox(t, server, moxClient, domain)
	client, err := identity.NewClient(strings.TrimSuffix(identityURL, "/")+"/identity/", clientID, secret)
	if err != nil {
		t.Fatal(err)
	}
	tokens := identity.NewTokens(client, &sealedSessions{svc: svc, store: store})
	WithIdentity(tokens)(svc)
	visitor := netip.MustParseAddr("192.0.2.10")

	// Signed in with tokens, no factor yet and no recovery address.
	login, err := svc.Login(ctx, LoginRequest{Email: address, Password: password})
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	userID := login.Session.UserID
	account, err := svc.SecondFactorAccount(ctx, userID)
	if err != nil {
		t.Fatalf("the account's factors: %v", err)
	}

	// Adding the email factor, as its routes do: the address is the one typed.
	factorAddress, confirmed, err := svc.EmailFactorAddress(ctx, userID, codesAddress)
	if err != nil || factorAddress != codesAddress || confirmed {
		t.Fatalf("EmailFactorAddress = %q %v, %v", factorAddress, confirmed, err)
	}
	enrollToken, err := tokens.BeginEmail(ctx, userID, account.ID, factorAddress)
	if err != nil {
		t.Fatalf("BeginEmail: %v", err)
	}
	code, seen := inbox.nextCode(t, 0)
	if _, _, err := tokens.FinishEmail(ctx, userID, account.ID, enrollToken, wrongCode(code)); !errors.Is(err, identity.ErrInvalidCode) {
		t.Fatalf("finishing with a wrong code: err = %v", err)
	}
	if _, _, err := tokens.FinishEmail(ctx, userID, account.ID, enrollToken, code); err != nil {
		t.Fatalf("FinishEmail: %v", err)
	}
	if err := svc.AdoptRecoveryAddress(ctx, userID, factorAddress); err != nil {
		t.Fatalf("AdoptRecoveryAddress: %v", err)
	}
	list, err := tokens.ListFactors(ctx, userID, account.ID)
	if err != nil {
		t.Fatalf("ListFactors: %v", err)
	}
	if len(list.Factors) != 1 || list.Factors[0].Type != identity.MethodEmail {
		t.Fatalf("factors after adding: %+v", list.Factors)
	}
	if got, ok, err := store.GetRecoveryAddress(ctx, userID); err != nil || !ok || got != codesAddress {
		t.Fatalf("recovery address %q %v, %v", got, ok, err)
	}

	// Signing in again asks for a code by email.
	_, err = svc.Login(ctx, LoginRequest{Email: address, Password: password, ClientIP: visitor})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("sign in with the factor: err = %v, want two-factor required", err)
	}
	if !slices.Contains(need.Factors, identity.MethodEmail) || need.EmailHint != MaskAddress(codesAddress) {
		t.Fatalf("asked for %v, hint %q", need.Factors, need.EmailHint)
	}
	sendCode(t, svc, need.PendingLoginToken, visitor)
	code, _ = inbox.nextCode(t, seen)
	if _, err := svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, wrongCode(code), visitor); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong code: err = %v", err)
	}
	result, err := svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, code, visitor)
	if err != nil || result.Session.Token == "" {
		t.Fatalf("right code: %+v, %v", result, err)
	}

	// A reset can't be proven with an emailed code: its link went there too.
	svc.sendResetLink(ctx, address, netip.Addr{})
	if err := svc.ResetPassword(ctx, PasswordReset{Token: mailer.token(t), New: chosen}); !errors.Is(err, ErrResetNeedsAdministrator) {
		t.Fatalf("reset: err = %v, want ErrResetNeedsAdministrator", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: password, ClientIP: visitor}); !errors.As(err, &need) {
		t.Fatalf("the old password after the refused reset: err = %v, want two-factor required", err)
	}
}

// sendCode has the server mail the sign-in's code, waiting out its limit of
// one code a minute per account once: the code adding the factor was the
// last one.
func sendCode(t *testing.T, svc *service, pendingLoginToken string, visitor netip.Addr) {
	t.Helper()
	err := svc.SendTwoFactorEmail(context.Background(), pendingLoginToken, visitor)
	var tooMany *ErrTooManyAttempts
	if errors.As(err, &tooMany) && tooMany.RetryAfter <= 2*time.Minute {
		t.Logf("waiting %s for the server's sending limit", tooMany.RetryAfter)
		time.Sleep(tooMany.RetryAfter + time.Second)
		err = svc.SendTwoFactorEmail(context.Background(), pendingLoginToken, visitor)
	}
	if err != nil {
		t.Fatalf("SendTwoFactorEmail: %v", err)
	}
}

// wrongCode is a six-digit code other than code.
func wrongCode(code string) string {
	if code == "000000" {
		return "111111"
	}
	return "000000"
}

// codeInbox is the mailbox the codes are mailed to, read over IMAP.
type codeInbox struct {
	server     *moxtest.Mox
	user, pass string
}

// codeSubject starts the subject of every code the server mails.
const codeSubject = "Your code: "

// nextCode waits for a code mailed after the message with UID after and
// returns it with its message's UID. Delivery is local, but through the
// queue, which took up to about 20 seconds in the test network.
func (m *codeInbox) nextCode(t *testing.T, after goimap.UID) (string, goimap.UID) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		code, uid, err := m.newest(after)
		if err != nil {
			t.Fatalf("reading the codes' inbox: %v", err)
		}
		if code != "" {
			return code, uid
		}
		if time.Now().After(deadline) {
			t.Fatal("no code arrived in the codes' inbox")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// newest returns the code of the newest code message after UID after, or ""
// when none has arrived. Each look is a connection of its own, so nothing
// announced on an earlier one is in the way.
func (m *codeInbox) newest(after goimap.UID) (code string, uid goimap.UID, err error) {
	c, err := m.server.DialIMAP()
	if err != nil {
		return "", 0, err
	}
	defer func() {
		if cerr := c.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	if err := c.Login(m.user, m.pass).Wait(); err != nil {
		return "", 0, fmt.Errorf("login: %w", err)
	}
	if _, err := c.Select("INBOX", &goimap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return "", 0, fmt.Errorf("select: %w", err)
	}
	data, err := c.UIDSearch(&goimap.SearchCriteria{Header: []goimap.SearchCriteriaHeaderField{{Key: "Subject", Value: strings.TrimSpace(codeSubject)}}}, nil).Wait()
	if err != nil {
		return "", 0, fmt.Errorf("search: %w", err)
	}
	var uids []goimap.UID
	for _, u := range data.AllUIDs() {
		if u > after {
			uids = append(uids, u)
		}
	}
	if len(uids) == 0 {
		return "", 0, nil
	}
	msgs, err := c.Fetch(goimap.UIDSetNum(uids...), &goimap.FetchOptions{UID: true, Envelope: true}).Collect()
	if err != nil {
		return "", 0, fmt.Errorf("fetch: %w", err)
	}
	for _, msg := range msgs {
		if msg.Envelope == nil || msg.UID <= uid {
			continue
		}
		if rest, ok := strings.CutPrefix(msg.Envelope.Subject, codeSubject); ok {
			code, uid = strings.TrimSpace(rest), msg.UID
		}
	}
	return code, uid, nil
}

// sealedSessions keeps the identity sessions of the test's accounts in the
// fake store, sealed as the server's own store keeps them. The accounts sign
// in with tokens from the start, so there is never a password to trade.
type sealedSessions struct {
	svc   *service
	store *fakeStore
}

func (s *sealedSessions) Load(ctx context.Context, userID, accountID string) (identity.Held, error) {
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return identity.Held{}, err
	}
	if !account.SignsInWithTokens() {
		return identity.Held{}, fmt.Errorf("account %q has no session", accountID)
	}
	refresh, err := s.svc.keys.Open(account.IdentityRefreshEncrypted, IdentityRefreshColumn.AD(account.ID))
	if err != nil {
		return identity.Held{}, fmt.Errorf("account %q: opening the refresh token: %w", accountID, err)
	}
	return identity.Held{RefreshToken: string(refresh), SessionID: account.IdentitySessionID}, nil
}

func (s *sealedSessions) Save(ctx context.Context, userID, accountID string, from identity.Held, g identity.Grant) error {
	if from.Password != "" {
		return fmt.Errorf("account %q: the test's accounts keep no password", accountID)
	}
	sealed, err := s.svc.sealIdentityRefresh(accountID, g)
	if err != nil {
		return err
	}
	return s.store.RotateIdentityRefresh(ctx, userID, accountID, from.SessionID, sealed)
}
