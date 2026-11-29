package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/imapio/webmail/backend/internal/config"
)

// ErrSystemMailOff means Imapio can't send mail, so nothing that needs a link works.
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
	if s.mailer == nil {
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
	if s.mailer == nil {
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
	// The old address must hear of it: changing this is how someone taking over
	// an account would lock its owner out.
	changed := map[string]any{"address": MaskAddress(link.Address)}
	switch {
	case s.mailer == nil, hadPrevious && previous == link.Address:
	case hadPrevious:
		notice := securityNotice(s.noticeLanguage(ctx, link.UserID), "recoveryAddressChanged", changed)
		s.sendNoticeTo(ctx, link.UserID, previous, notice)
	default:
		user, err := s.store.GetUserByID(ctx, link.UserID)
		if err != nil {
			return fmt.Errorf("auth: confirm recovery address: %w", err)
		}
		notice := securityNotice(s.personLanguage(ctx, link.UserID, user.SignInSubject()), "recoveryAddressChanged", changed)
		s.sendNoticeTo(ctx, link.UserID, user.SignInSubject(), notice)
	}
	slog.Default().InfoContext(ctx, "auth: recovery address confirmed", "event", "recovery_address_confirmed",
		"userID", link.UserID, "clientIP", proof.ClientIP)
	return nil
}
