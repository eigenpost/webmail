package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// ErrPasswordChangeUnsupported means the operator named no way to change passwords
// on this person's mail server.
var ErrPasswordChangeUnsupported = errors.New("auth: password change not supported on this mail server")

// PasswordChange is what a person submits to change their password.
type PasswordChange struct {
	Grant    string // never logged
	Current  string // never logged; set by ChangePassword from the grant or the stored copy
	New      string // never logged
	ClientIP netip.Addr
}

// MailAdmin is an adapter: what the Service needs from one mail server's
// account features. internal/mailadmin's *Stalwart is the only one so far.
type MailAdmin interface {
	ChangePassword(ctx context.Context, username, current, next string) error
	HasAccountPower(ctx context.Context, credential mailadmin.Credential) (bool, error)
	DomainID(ctx context.Context, credential mailadmin.Credential, domain string) (string, error)
	AccountExists(ctx context.Context, credential mailadmin.Credential, localPart, domainID string) (bool, error)
	CreateMailbox(ctx context.Context, credential mailadmin.Credential, localPart, domainID, password string) error
}

// MailAdminFinder returns the adapter for a domain's mail server, nil when it
// has none. The operator configuration decides.
type MailAdminFinder func(domain string) MailAdmin

// WithMailAdmin lets people change their password on the servers find has an adapter for.
func WithMailAdmin(find MailAdminFinder) ServiceOption {
	return func(s *service) { s.findMailAdmin = find }
}

// adminFor returns what changes passwords on user's mail server, or nil: the
// bundled server for a domain it serves, else the operator's adapter.
func (s *service) adminFor(user User) passwordAdmin {
	domain := domainOf(user.SignInSubject())
	if bundled := s.bundledFor(domain); bundled != nil {
		return bundledPasswords{bundled}
	}
	if s.findMailAdmin == nil {
		return nil
	}
	// A nil adapter in the interface would read as one.
	if admin := s.findMailAdmin(domain); admin != nil {
		return admin
	}
	return nil
}

// PasswordChangeSupported implements Service.PasswordChangeSupported.
func (s *service) PasswordChangeSupported(ctx context.Context, userID string) (bool, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("auth: password change supported: %w", err)
	}
	return s.adminFor(user) != nil, nil
}

// PasswordChangedAt implements Service.PasswordChangedAt.
func (s *service) PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error) {
	at, err := s.store.PasswordChangedAt(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: password changed at: %w", err)
	}
	return at, nil
}

// ChangePassword implements Service.ChangePassword.
func (s *service) ChangePassword(ctx context.Context, userID, keepSession string, change PasswordChange) error {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: change password: %w", err)
	}
	if has, err := s.userHasPassword(ctx, user); err != nil || !has {
		if err != nil {
			return err
		}
		return ErrNoPassword
	}
	admin := s.adminFor(user)
	if admin == nil {
		return ErrPasswordChangeUnsupported
	}
	if change.New == "" {
		return &mailadmin.ErrRejected{Reason: "Enter a new password."}
	}

	verified, err := s.requireGrant(change.Grant, userID, ActionChangePassword)
	if err != nil {
		return err
	}
	account, err := s.store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
	if err != nil {
		return fmt.Errorf("auth: change password: %w", err)
	}
	// A mailbox signing in with tokens has no stored password to change it
	// with: after the verification, the bundled server sets the new one as
	// its administrator.
	bundled, asAdministrator := admin.(bundledPasswords)
	asAdministrator = asAdministrator && (s.identityFor(account) || account.SignsInWithTokens())
	if asAdministrator {
		if err := checkBundledPassword(change.New); err != nil {
			return err
		}
		if err := bundled.SetMailboxPassword(ctx, account.IMAPUsername, change.New); err != nil {
			return err
		}
	} else {
		if change.Current, err = s.currentPassword(ctx, user, account, verified); err != nil {
			return err
		}
		err = admin.ChangePassword(ctx, account.IMAPUsername, change.Current, change.New)
		if errors.Is(err, mailadmin.ErrWrongPassword) {
			return ErrInvalidCredentials
		}
		if err != nil {
			return err
		}
	}

	// The password has changed, so finish even if the person has gone. A failure
	// from here on doesn't undo that, so it's logged and the change still succeeds.
	ctx = context.WithoutCancel(ctx)
	log := slog.Default().With("event", "password_changed", "userID", userID, "accountID", account.ID, "clientIP", change.ClientIP)
	// If this fails the stored copy is out of date, which the mail connection
	// finds out and asks the person to sign in again, as after any change made
	// elsewhere.
	if asAdministrator {
		// The mail server ended the mailbox's sessions, this account's too:
		// it signs in again with the new password.
		if err := s.signInAgain(ctx, userID, account, change.New); err != nil {
			log.ErrorContext(ctx, "auth: password changed, but signing the account in again failed", "error", err)
		}
	} else if err := s.storeChangedPassword(ctx, account, change); err != nil {
		log.ErrorContext(ctx, "auth: password changed, but saving it failed", "error", err)
	}
	s.verifications.use(change.Grant)
	if err := s.store.SetPasswordChangedAt(ctx, userID, s.now()); err != nil {
		log.ErrorContext(ctx, "auth: password changed, but recording when failed", "error", err)
	}
	if _, err := s.store.DeleteOtherSessions(ctx, userID, keepSession); err != nil {
		log.ErrorContext(ctx, "auth: password changed, but ending other sessions failed", "error", err)
	}
	if err := s.store.RevokeAllAssistantConnections(ctx, userID, s.now()); err != nil {
		log.ErrorContext(ctx, "auth: password changed, but revoking assistant connections failed", "error", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "change password", func() error { return s.closer.CloseAccount(ctx, account.ID) })
	}
	s.sendSecurityNotice(ctx, userID, securityNotice(s.personLanguage(ctx, userID, user.SignInSubject()), "passwordChanged", nil))
	log.InfoContext(ctx, "auth: password changed")
	return nil
}

// currentPassword is what the mail server needs as the current password: the one
// typed to verify, already checked, else the stored copy. The copy is tried over
// IMAP first, which states the client's address; a wrong one sent to the
// management API would count against Eigenpost's own.
func (s *service) currentPassword(ctx context.Context, user User, account MailAccount, verified grant) (string, error) {
	encrypted, ad := verified.password, grantAD(verified.userID)
	if encrypted == nil {
		encrypted, ad = account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID)
	}
	plain, err := s.keys.Open(encrypted, ad)
	if err != nil {
		return "", fmt.Errorf("auth: change password: decrypt: %w", err)
	}
	if verified.password == nil {
		if err := s.checkPassword(ctx, user.SignInSubject(), string(plain)); err != nil {
			if errors.Is(err, ErrInvalidCredentials) {
				return "", ErrPasswordNeeded
			}
			return "", err
		}
	}
	return string(plain), nil
}

// storeChangedPassword replaces the stored IMAP password, and the SMTP and Sieve
// ones where they were the same password. Someone may have set a separate one
// for those on purpose, and this change didn't touch it.
func (s *service) storeChangedPassword(ctx context.Context, account MailAccount, change PasswordChange) error {
	// Each column gets its own sealed copy: a sealed value names its column.
	seal := func(column secrets.Column) ([]byte, error) {
		secret, err := s.keys.Seal([]byte(change.New), column.AD(account.ID))
		if err != nil {
			return nil, fmt.Errorf("encrypt: %w", err)
		}
		return secret, nil
	}
	secret, err := seal(IMAPSecretColumn)
	if err != nil {
		return err
	}
	update := MailAccount{IMAPSecretEncrypted: secret, CredentialStatus: CredentialStatusOK}
	if s.holdsPassword(account.SMTPSecretEncrypted, SMTPSecretColumn.AD(account.ID), change.Current) {
		if update.SMTPSecretEncrypted, err = seal(SMTPSecretColumn); err != nil {
			return err
		}
	}
	if s.holdsPassword(account.SieveSecretEncrypted, SieveSecretColumn.AD(account.ID), change.Current) {
		if update.SieveSecretEncrypted, err = seal(SieveSecretColumn); err != nil {
			return err
		}
	}
	return s.store.UpdateMailAccountCredentials(ctx, account.OwnerUserID, account.ID, update)
}

func (s *service) holdsPassword(encrypted, ad []byte, password string) bool {
	if len(encrypted) == 0 {
		return false
	}
	stored, err := s.keys.Open(encrypted, ad)
	if err != nil {
		slog.Default().Warn("auth: a stored secret could not be read, so it was left as it is", "error", err)
		return false
	}
	return bytes.Equal(stored, []byte(password))
}

// SignInAtFinder returns the only webmail address a domain's people may sign
// in at, "" for anywhere. The operator configuration decides.
type SignInAtFinder func(domain string) string

// WithSignInAddresses limits each domain's sign-in to the address find names.
func WithSignInAddresses(find SignInAtFinder) ServiceOption {
	return func(s *service) { s.signInAt = find }
}

// SignInAlsoFinder returns the webmail addresses a domain's people may sign
// in at besides the one SignInAtFinder names.
type SignInAlsoFinder func(domain string) []string

// WithSignInAlsoAt lets a domain limited to its own address sign in at the
// addresses find names too.
func WithSignInAlsoAt(find SignInAlsoFinder) ServiceOption {
	return func(s *service) { s.signInAlso = find }
}

// checkSignInAddress refuses an address whose domain signs in only elsewhere,
// unless it is an administrator's: they work at every client's address.
// A request without a host isn't from a browser and isn't limited. The
// refusal names the domain's own address, where it always signs in.
func (s *service) checkSignInAddress(ctx context.Context, address, host string) error {
	if s.signInAt == nil || host == "" {
		return nil
	}
	domain := domainOf(address)
	at := s.signInAt(domain)
	if at == "" || sameHost(at, host) {
		return nil
	}
	if s.signInAlso != nil {
		for _, also := range s.signInAlso(domain) {
			if sameHost(also, host) {
				return nil
			}
		}
	}
	user, err := s.store.FindUserBySignInAddress(ctx, address)
	switch {
	case err == nil && user.IsAdministrator:
		return nil
	case err != nil && !errors.Is(err, ErrUserNotFound):
		return fmt.Errorf("auth: sign-in address: %w", err)
	}
	return &ErrWrongAddress{SignInAt: at}
}

// sameHost reports whether the webmail address is at host, which may carry a port.
func sameHost(webmail, host string) bool {
	u, err := url.Parse(webmail)
	return err == nil && strings.EqualFold(u.Host, host)
}
