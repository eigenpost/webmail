package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

// ErrSystemMailOff means Eigenpost can't send mail, so nothing that needs a link works.
var ErrSystemMailOff = errors.New("auth: system mail is not configured")

// ErrInvalidAddress means a recovery address is malformed or one of the person's own mailboxes.
var ErrInvalidAddress = errors.New("auth: not a usable recovery address")

// RecoveryAddressState is a person's recovery address, as they may see it.
type RecoveryAddressState struct {
	// Address is confirmed, Pending waits for its link; both masked, "" for none.
	Address string
	Pending string
}

// MaskAddress keeps the first letter of the local part and the domain, so a
// person recognises their address without a stolen session reading it.
func MaskAddress(address string) string {
	local, domain, ok := strings.Cut(address, "@")
	if !ok || local == "" {
		return "***"
	}
	return local[:1] + "***@" + domain
}

// RecoveryAddress implements Service.RecoveryAddress.
func (s *service) RecoveryAddress(ctx context.Context, userID string) (RecoveryAddressState, error) {
	if !s.mailOn() {
		return RecoveryAddressState{}, ErrSystemMailOff
	}
	if err := s.requireHasPassword(ctx, userID); err != nil {
		return RecoveryAddressState{}, err
	}
	var state RecoveryAddressState
	address, ok, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		return state, fmt.Errorf("auth: recovery address: %w", err)
	}
	if ok {
		state.Address = MaskAddress(address)
	}
	pending, ok, err := s.store.PendingRecoveryAddress(ctx, userID, s.now())
	if err != nil {
		return state, fmt.Errorf("auth: recovery address: %w", err)
	}
	if ok {
		state.Pending = MaskAddress(pending)
	}
	return state, nil
}

// ChangeRecoveryAddress implements Service.ChangeRecoveryAddress.
func (s *service) ChangeRecoveryAddress(ctx context.Context, userID string, proof TwoFactorProof, address string) error {
	if !s.mailOn() {
		return ErrSystemMailOff
	}
	address, err := config.NormalizeAddress(address)
	if err != nil {
		return ErrInvalidAddress
	}
	if _, err := s.requireGrant(proof.Grant, userID, ActionChangeRecovery); err != nil {
		return err
	}
	if err := s.requireHasPassword(ctx, userID); err != nil {
		return err
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: change recovery address: %w", err)
	}
	own, err := s.ownsMailbox(ctx, user, address)
	if err != nil {
		return err
	}
	if own {
		// A recovery address inside the mailbox it recovers would be lost with it.
		return ErrInvalidAddress
	}
	if err := s.emailFactorMayGo(ctx, userID); err != nil {
		return err
	}

	token, err := newLinkToken()
	if err != nil {
		return err
	}
	if _, err := s.store.CreateAccountLink(ctx, token, AccountLink{
		Kind: LinkConfirmRecovery, UserID: userID, Address: address,
		ExpiresAt: s.now().Add(linkLifetime[LinkConfirmRecovery]),
	}); err != nil {
		return fmt.Errorf("auth: change recovery address: %w", err)
	}
	msg := confirmRecoveryMessage(s.personLanguage(ctx, userID, user.SignInSubject()), user.SignInSubject(), s.link(user.SignInSubject(), "/confirm-recovery", token))
	msg.Account = user.SignInSubject()
	if err := s.mailer.SendSystemMail(ctx, address, msg); err != nil {
		return err
	}
	s.verifications.use(proof.Grant)
	slog.Default().InfoContext(ctx, "auth: recovery address change requested", "event", "recovery_address_changed",
		"userID", userID, "clientIP", proof.ClientIP)
	return nil
}

// EmailFactorAddress implements Service.EmailFactorAddress.
func (s *service) EmailFactorAddress(ctx context.Context, userID, requested string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	address, ok, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		return "", false, fmt.Errorf("auth: email factor: %w", err)
	}
	if ok {
		return address, true, nil
	}
	address, err = config.NormalizeAddress(requested)
	if err != nil {
		return "", false, ErrInvalidAddress
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return "", false, fmt.Errorf("auth: email factor: %w", err)
	}
	own, err := s.ownsMailbox(ctx, user, address)
	if err != nil {
		return "", false, err
	}
	if own {
		// As for a recovery address: codes inside the mailbox they guard
		// would be lost with it.
		return "", false, ErrInvalidAddress
	}
	return address, false, nil
}

// AdoptRecoveryAddress implements Service.AdoptRecoveryAddress.
func (s *service) AdoptRecoveryAddress(ctx context.Context, userID, address string) error {
	previous, hadPrevious, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: adopt recovery address: %w", err)
	}
	if err := s.store.SetRecoveryAddress(ctx, userID, address); err != nil {
		return fmt.Errorf("auth: adopt recovery address: %w", err)
	}
	// A change asked for before would otherwise replace the address the
	// factor now sends codes to.
	if err := s.store.CancelPendingRecoveryAddress(ctx, userID); err != nil {
		return fmt.Errorf("auth: adopt recovery address: %w", err)
	}
	if err := s.noticeRecoveryChange(ctx, userID, previous, hadPrevious, address); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: recovery address confirmed by an emailed code", "event", "recovery_address_confirmed", "userID", userID)
	return nil
}

// noticeRecoveryChange tells the person their recovery address is now
// address: at the old one when there was one, since changing this is how
// someone taking over an account would lock its owner out; else at the
// mailbox.
func (s *service) noticeRecoveryChange(ctx context.Context, userID, previous string, hadPrevious bool, address string) error {
	changed := map[string]any{"address": MaskAddress(address)}
	switch {
	case !s.mailOn(), hadPrevious && previous == address:
	case hadPrevious:
		notice := securityNotice(s.noticeLanguage(ctx, userID), "recoveryAddressChanged", changed)
		s.sendNoticeTo(ctx, userID, previous, notice)
	default:
		user, err := s.store.GetUserByID(ctx, userID)
		if err != nil {
			return fmt.Errorf("auth: recovery address notice: %w", err)
		}
		notice := securityNotice(s.personLanguage(ctx, userID, user.SignInSubject()), "recoveryAddressChanged", changed)
		s.sendNoticeTo(ctx, userID, user.SignInSubject(), notice)
	}
	return nil
}

// emailFactor returns the email factor the bundled server keeps for userID's
// primary mailbox, with the account and how many factors it has in all; ok is
// false when there is none or the mailbox keeps its factors elsewhere.
func (s *service) emailFactor(ctx context.Context, userID string) (account MailAccount, factor identity.Factor, count int, ok bool, _ error) {
	account, err := s.factorAccount(ctx, userID)
	if errors.Is(err, ErrFactorsNotOnServer) {
		return MailAccount{}, identity.Factor{}, 0, false, nil
	}
	if err != nil {
		return MailAccount{}, identity.Factor{}, 0, false, err
	}
	list, err := s.identity.ListFactors(ctx, userID, account.ID)
	if err != nil {
		return MailAccount{}, identity.Factor{}, 0, false, identityUnavailable(err)
	}
	for _, f := range list.Factors {
		if f.Type == identity.MethodEmail {
			return account, f, len(list.Factors), true, nil
		}
	}
	return account, identity.Factor{}, len(list.Factors), false, nil
}

// emailFactorMayGo is ErrLastFactor when the email factor, which a new
// recovery address removes, is userID's only factor and their domain requires
// one: said before a link is sent, not after it is followed.
func (s *service) emailFactorMayGo(ctx context.Context, userID string) error {
	account, _, count, ok, err := s.emailFactor(ctx, userID)
	if err != nil || !ok || count > 1 || s.factorRequired == nil {
		return err
	}
	required, err := s.factorRequired(ctx, account.IMAPUsername)
	if err != nil {
		return identityUnavailable(err)
	}
	if required {
		return ErrLastFactor
	}
	return nil
}

// removeEmailFactor removes the bundled server's email factor of userID, whose
// codes went to the recovery address just replaced: the person adds it again
// for the new one. A failure is logged; the new address stands either way.
func (s *service) removeEmailFactor(ctx context.Context, userID string) {
	account, factor, _, ok, err := s.emailFactor(ctx, userID)
	if err == nil && ok {
		err = s.identity.RemoveFactor(ctx, userID, account.ID, factor.ID)
		if err == nil {
			slog.Default().InfoContext(ctx, "auth: the email factor went with the old recovery address", "userID", userID, "accountID", account.ID)
			return
		}
	}
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: the recovery address changed, but removing the email factor failed", "userID", userID, "error", err)
	}
}

func (s *service) ownsMailbox(ctx context.Context, user User, address string) (bool, error) {
	if user.SignInAddress != nil && *user.SignInAddress == address {
		return true, nil
	}
	accounts, err := s.store.ListMailAccounts(ctx, user.ID)
	if err != nil {
		return false, fmt.Errorf("auth: change recovery address: %w", err)
	}
	for _, a := range accounts {
		if strings.EqualFold(a.IMAPUsername, address) {
			return true, nil
		}
	}
	return false, nil
}

// ConfirmRecoveryAddress implements Service.ConfirmRecoveryAddress.
func (s *service) ConfirmRecoveryAddress(ctx context.Context, token string, proof TwoFactorProof) error {
	attempt, wait, ok := s.linkLimit.Acquire(ipKey(proof.ClientIP))
	if !ok {
		return s.tooManyAttempts(ctx, "link", "", wait)
	}
	link, err := s.store.FindAccountLink(ctx, token, LinkConfirmRecovery, s.now())
	if err != nil {
		return err // A failure: the attempt stays counted.
	}
	attempt.Release()
	if err := s.requireHasPassword(ctx, link.UserID); err != nil {
		return err
	}
	if link, err = s.store.UseAccountLink(ctx, token, LinkConfirmRecovery, s.now()); err != nil {
		return err
	}
	previous, hadPrevious, err := s.store.GetRecoveryAddress(ctx, link.UserID)
	if err != nil {
		return fmt.Errorf("auth: confirm recovery address: %w", err)
	}
	if err := s.store.SetRecoveryAddress(ctx, link.UserID, link.Address); err != nil {
		return fmt.Errorf("auth: confirm recovery address: %w", err)
	}
	if !hadPrevious || previous != link.Address {
		s.removeEmailFactor(context.WithoutCancel(ctx), link.UserID)
	}
	if err := s.noticeRecoveryChange(ctx, link.UserID, previous, hadPrevious, link.Address); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: recovery address confirmed", "event", "recovery_address_confirmed",
		"userID", link.UserID, "clientIP", proof.ClientIP)
	return nil
}
