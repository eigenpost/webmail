package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// ErrResetCodeRequired means the reset also needs a two-factor or recovery code.
var ErrResetCodeRequired = errors.New("auth: two-factor code required")

// ErrResetUnavailable means this person can't reset here: on a server other
// than the bundled one, the password Eigenpost keeps is out of date, or the
// account can manage other accounts.
var ErrResetUnavailable = errors.New("auth: password reset not available for this account")

var (
	// Every request counts, failed or not: each one can send a mail. A client
	// gets more than an address, since many people can share one network.
	resetAddressLimit = config.Limit{Attempts: 3, Window: time.Hour}
	resetClientLimit  = config.Limit{Attempts: 20, Window: time.Hour}
	badLinkLimit      = config.Limit{Attempts: 10, Window: 15 * time.Minute}
)

// resetWorkTimeout bounds the work behind one reset request.
const resetWorkTimeout = time.Minute

// PasswordReset is what a person submits from a reset link.
type PasswordReset struct {
	Token    string // never logged
	New      string // never logged
	Code     string // empty until asked for
	ClientIP netip.Addr
}

// PasswordResetAvailable implements Service.PasswordResetAvailable.
func (s *service) PasswordResetAvailable() bool {
	return s.mailOn() && (s.findMailAdmin != nil || s.findBundled != nil)
}

// RequestPasswordReset implements Service.RequestPasswordReset.
func (s *service) RequestPasswordReset(ctx context.Context, email string, clientIP netip.Addr) error {
	if !s.PasswordResetAvailable() {
		return ErrSystemMailOff
	}
	address, err := config.NormalizeAddress(email)
	if err != nil {
		return nil // Answered like any other address.
	}
	if _, wait, ok := s.resetClientLimit.Acquire(ipKey(clientIP)); !ok {
		return s.tooManyAttempts(ctx, "password reset", address, wait)
	}
	if _, wait, ok := s.resetAddressLimit.Acquire(addressKey(address)); !ok {
		return s.tooManyAttempts(ctx, "password reset", address, wait)
	}

	// The answer doesn't wait for the work, so a known address and an unknown
	// one take the same time. The work keeps the request's values, such as the
	// client's address that is passed on to the mail server.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), resetWorkTimeout)
	stop := func() bool { return false }
	if s.background != nil {
		stop = context.AfterFunc(s.background, cancel)
	}
	go func() {
		defer cancel()
		defer stop()
		s.sendResetLink(work, address, clientIP)
	}()
	return nil
}

// sendResetLink mails a reset link if address may reset. Every refusal is
// logged, never answered.
func (s *service) sendResetLink(ctx context.Context, address string, clientIP netip.Addr) {
	log := slog.Default().With("event", "password_reset_requested", "domain", domainOf(address), "clientIP", clientIP)
	user, err := s.store.FindUserBySignInAddress(ctx, address)
	if errors.Is(err, ErrUserNotFound) {
		log.InfoContext(ctx, "auth: no reset link sent: nobody signs in with this address")
		return
	}
	if err != nil {
		log.ErrorContext(ctx, "auth: no reset link sent", "error", err)
		return
	}
	log = log.With("userID", user.ID)
	recovery, ok, err := s.store.GetRecoveryAddress(ctx, user.ID)
	if err != nil {
		log.ErrorContext(ctx, "auth: no reset link sent", "error", err)
		return
	}
	if !ok {
		log.InfoContext(ctx, "auth: no reset link sent: no confirmed recovery address")
		return
	}
	if _, err := s.resetTarget(ctx, user); err != nil {
		log.InfoContext(ctx, "auth: no reset link sent", "reason", err)
		return
	}

	token, err := newLinkToken()
	if err != nil {
		log.ErrorContext(ctx, "auth: no reset link sent", "error", err)
		return
	}
	if _, err := s.store.CreateAccountLink(ctx, token, AccountLink{
		Kind: LinkReset, UserID: user.ID, ExpiresAt: s.now().Add(linkLifetime[LinkReset]),
	}); err != nil {
		log.ErrorContext(ctx, "auth: no reset link sent", "error", err)
		return
	}
	msg := resetMessage(s.personLanguage(ctx, user.ID, address), s.link(address, "/reset-password", token))
	msg.Account = address
	if err := s.mailer.SendSystemMail(ctx, recovery, msg); err != nil {
		log.ErrorContext(ctx, "auth: reset link not sent", "error", err)
		return
	}
	log.InfoContext(ctx, "auth: reset link sent")
}

// resetTarget is whose password a reset sets, and how.
type resetTarget struct {
	account MailAccount
	// bundled is set for a mailbox on the bundled server, which sets the new
	// password as its administrator; stored is then empty.
	bundled BundledServer
	// stored is the password Eigenpost keeps, checked, which another server
	// changes the password with.
	stored string
}

// resetTarget checks that user may reset through Eigenpost and returns how.
// It refuses administrators, addresses the lists refuse and provider
// accounts. On the bundled server that is all: it sets the password as its
// administrator, with no stored password involved. Elsewhere it also refuses
// a stored password the mail server no longer accepts, and any account the
// mail server lets manage others. The password is tried over IMAP first,
// which tells the mail server the client's address; a wrong one sent to the
// management API would count against Eigenpost's own.
func (s *service) resetTarget(ctx context.Context, user User) (resetTarget, error) {
	subject := user.SignInSubject()
	admin := s.adminFor(user)
	switch {
	case user.IsAdministrator:
		return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("an Eigenpost administrator"))
	case !s.signInAllowed(ctx, subject, ""):
		return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("the rules refuse the address sign-in"))
	case admin == nil:
		return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("no way to change passwords on this mail server"))
	}
	account, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return resetTarget{}, fmt.Errorf("auth: reset: %w", err)
	}
	if account.IsProvider() {
		return resetTarget{}, errors.Join(ErrNoPassword, errors.New("the user signs in through a provider"))
	}
	if bundled, ok := admin.(bundledPasswords); ok {
		return resetTarget{account: account, bundled: bundled.BundledServer}, nil
	}
	if account.CredentialStatus != CredentialStatusOK {
		return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("the stored password is out of date"))
	}
	stored, err := s.keys.Open(account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID))
	if err != nil {
		return resetTarget{}, fmt.Errorf("auth: reset: decrypt: %w", err)
	}
	if err := s.checkPassword(ctx, subject, string(stored)); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("the mail server refuses the stored password"))
		}
		return resetTarget{}, err
	}
	power, err := admin.HasAccountPower(ctx, mailadmin.Password(account.IMAPUsername, string(stored)))
	if err != nil {
		return resetTarget{}, err
	}
	if power {
		return resetTarget{}, errors.Join(ErrResetUnavailable, errors.New("the account can manage other accounts"))
	}
	return resetTarget{account: account, stored: string(stored)}, nil
}

// ResetPassword implements Service.ResetPassword.
func (s *service) ResetPassword(ctx context.Context, req PasswordReset) error {
	if !s.PasswordResetAvailable() {
		return ErrSystemMailOff
	}
	attempt, wait, ok := s.linkLimit.Acquire(ipKey(req.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "link", "", wait)
	}
	link, err := s.store.FindAccountLink(ctx, req.Token, LinkReset, s.now())
	if err != nil {
		return err // A failure: the attempt stays counted.
	}
	attempt.Release()
	user, err := s.store.GetUserByID(ctx, link.UserID)
	if err != nil {
		return fmt.Errorf("auth: reset: %w", err)
	}
	if has, err := s.userHasPassword(ctx, user); err != nil || !has {
		if err != nil {
			return err
		}
		return ErrNoPassword
	}
	if err := s.requireResetCode(ctx, user, req); err != nil {
		return err
	}
	if req.New == "" {
		return &mailadmin.ErrRejected{Reason: "Enter a new password."}
	}
	target, err := s.resetTarget(ctx, user)
	if err != nil {
		return err
	}
	account := target.account

	if target.bundled != nil {
		if err := checkBundledPassword(req.New); err != nil {
			return err
		}
		if s.identityFor(account) {
			// Checked after the password, so a recovery code isn't used up
			// on a reset that then fails for a password too short.
			if err := s.checkServerResetCode(ctx, account, req); err != nil {
				return err
			}
		}
		if err := target.bundled.SetMailboxPassword(ctx, account.IMAPUsername, req.New); err != nil {
			return err
		}
	} else {
		err = s.adminFor(user).ChangePassword(ctx, account.IMAPUsername, target.stored, req.New)
		if errors.Is(err, mailadmin.ErrWrongPassword) {
			return ErrResetUnavailable
		}
		if err != nil {
			return err
		}
	}

	// The password has changed; finish even if the person has gone.
	ctx = context.WithoutCancel(ctx)
	log := slog.Default().With("event", "password_reset", "userID", user.ID, "clientIP", req.ClientIP)
	if _, err := s.store.UseAccountLink(ctx, req.Token, LinkReset, s.now()); err != nil {
		log.WarnContext(ctx, "auth: password reset, but the link was already used by another request", "error", err)
	}
	if target.bundled != nil {
		// The mail server ended the mailbox's token sessions; the person's
		// own account signs in again with the new password, so mail
		// scheduled to go keeps going.
		if err := s.signInAgain(ctx, user.ID, account, req.New); err != nil {
			log.ErrorContext(ctx, "auth: password reset, but signing the account in again failed", "error", err)
		}
	} else if err := s.storeChangedPassword(ctx, account, PasswordChange{Current: target.stored, New: req.New}); err != nil {
		log.ErrorContext(ctx, "auth: password reset, but saving it failed", "error", err)
	}
	if err := s.store.SetPasswordChangedAt(ctx, user.ID, s.now()); err != nil {
		log.ErrorContext(ctx, "auth: password reset, but recording when failed", "error", err)
	}
	if err := s.EndSessions(ctx, user.ID); err != nil {
		log.ErrorContext(ctx, "auth: password reset, but ending sessions failed", "error", err)
	}
	if err := s.store.RevokeAllAssistantConnections(ctx, user.ID, s.now()); err != nil {
		log.ErrorContext(ctx, "auth: password reset, but revoking assistant connections failed", "error", err)
	}
	if target.bundled != nil {
		// Anyone else holding this mailbox keeps a password or session that
		// no longer works, as after a set-password link.
		s.signOutHolders(ctx, log, account.IMAPUsername)
	}
	notice := resetNoticeMessage(s.personLanguage(ctx, user.ID, user.SignInSubject()))
	notice.Account = user.SignInSubject()
	if err := s.mailer.SendSystemMail(ctx, user.SignInSubject(), notice); err != nil {
		log.ErrorContext(ctx, "auth: password reset, but the notice wasn't sent", "error", err)
	}
	log.InfoContext(ctx, "auth: password reset")
	return nil
}

// checkServerResetCode has the bundled server, which keeps the second
// factors of the mailboxes on it, check the reset's code, under the two-factor
// limit as Eigenpost's own codes are. Only an authenticator or recovery code
// counts there: an emailed code would come to the inbox the reset link did.
func (s *service) checkServerResetCode(ctx context.Context, account MailAccount, req PasswordReset) error {
	subject := account.IMAPUsername
	attempt, wait, ok := s.twoFactorLimit.Acquire(addressKey(subject), ipKey(req.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "two-factor", subject, wait)
	}
	err := s.identity.CheckReset(ctx, subject, strings.TrimSpace(req.Code), req.ClientIP)
	var tooMany *identity.TooManyAttemptsError
	switch {
	case err == nil:
		attempt.Release()
		if req.Code != "" {
			s.twoFactorLimit.Reset(addressKey(subject))
		}
		return nil
	case errors.Is(err, identity.ErrInvalidCode):
		return ErrInvalidCode // A failure: the attempt stays counted.
	case errors.Is(err, identity.ErrCodeRequired):
		attempt.Release()
		return ErrResetCodeRequired
	case errors.Is(err, identity.ErrNeedsAdministrator):
		attempt.Release()
		return ErrResetNeedsAdministrator
	case errors.As(err, &tooMany):
		attempt.Release()
		return s.tooManyAttempts(ctx, "mail server", subject, tooMany.RetryAfter)
	default:
		// ErrNotFound among them: a mailbox Eigenpost holds that the mail
		// server doesn't know is the server's fault, never the person's.
		attempt.Release()
		return identityUnavailable(err)
	}
}

// requireResetCode asks a person with two-factor on for a code, under the
// two-factor limit, so a reset link alone never gets past it.
func (s *service) requireResetCode(ctx context.Context, user User, req PasswordReset) error {
	cred, has, err := s.store.GetTwoFactorCredential(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("auth: reset: %w", err)
	}
	if !has || len(cred.TOTPSecretEncrypted) == 0 {
		return nil
	}
	if req.Code == "" {
		return ErrResetCodeRequired
	}
	subject := user.SignInSubject()
	attempt, wait, ok := s.twoFactorLimit.Acquire(addressKey(subject), ipKey(req.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "two-factor", subject, wait)
	}
	if !s.verifyTOTPOrRecoveryCode(ctx, user.ID, cred, req.Code) {
		return ErrInvalidCode // A failure: the attempt stays counted.
	}
	attempt.Release()
	s.twoFactorLimit.Reset(addressKey(subject))
	return nil
}
