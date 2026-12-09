package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/i18n"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// A set-password link lets a mailbox's owner choose its password on the
// bundled server: an administrator sends it to an address outside the
// mailbox and never sees or types the password, and Eigenpost keeps no copy.

// SetPassword is what a person submits from a set-password link.
type SetPassword struct {
	Token    string // never logged
	Password string // never logged
	ClientIP netip.Addr
}

// SetPasswordLinksAvailable implements Service.SetPasswordLinksAvailable.
func (s *service) SetPasswordLinksAvailable(mailbox string) bool {
	return s.mailOn() && s.bundledFor(domainOf(strings.ToLower(strings.TrimSpace(mailbox)))) != nil
}

// SendSetPasswordLink implements Service.SendSetPasswordLink.
func (s *service) SendSetPasswordLink(ctx context.Context, adminUserID, mailbox, sendTo string) error {
	admin, err := s.requireAdministrator(ctx, adminUserID)
	if err != nil {
		return err
	}
	mailbox, err = config.NormalizeAddress(mailbox)
	if err != nil {
		return fmt.Errorf("auth: set-password link: %w", mailadmin.ErrNotFound)
	}
	if !s.mailOn() || s.bundledFor(domainOf(mailbox)) == nil {
		return ErrSystemMailOff
	}
	sendTo, err = config.NormalizeAddress(sendTo)
	if err != nil || sendTo == mailbox {
		return ErrInvalidAddress
	}

	token, err := newLinkToken()
	if err != nil {
		return err
	}
	// A new link replaces the mailbox's open one, so only the latest works.
	if _, err := s.store.CreateAccountLink(ctx, token, AccountLink{
		Kind: LinkSetPassword, Address: mailbox, RecoveryAddress: sendTo, CreatedBy: admin.ID,
		ExpiresAt: s.now().Add(linkLifetime[LinkSetPassword]),
	}); err != nil {
		return fmt.Errorf("auth: set-password link: %w", err)
	}
	// The administrator chose to send it, so their language comes first; the
	// mailbox's brand is the fallback.
	lang := i18n.Choose(s.preferredLanguage(ctx, admin.ID), s.brandLanguageOf(mailbox))
	msg := setPasswordMessage(lang, mailbox, s.link(mailbox, "/set-password", token))
	msg.Account = mailbox
	if err := s.mailer.SendSystemMail(ctx, sendTo, msg); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: set-password link sent", "event", "set_password_link_sent", "adminUserID", admin.ID, "domain", domainOf(mailbox))
	return nil
}

// findSetPasswordLink finds an open set-password link, counting the attempt
// against the client's limit on links that didn't work, as the other emailed
// links do: a working link gives its attempt back, so a person retyping a
// password is never slowed down, while guessing tokens is.
func (s *service) findSetPasswordLink(ctx context.Context, token string, clientIP netip.Addr) (AccountLink, error) {
	attempt, wait, ok := s.linkLimit.Acquire(ipKey(clientIP))
	if !ok {
		return AccountLink{}, s.tooManyAttempts(ctx, "link", "", wait)
	}
	link, err := s.store.FindAccountLink(ctx, token, LinkSetPassword, s.now())
	if err != nil {
		return AccountLink{}, err // A failure: the attempt stays counted.
	}
	attempt.Release()
	return link, nil
}

// SetPasswordLinkAddress implements Service.SetPasswordLinkAddress.
func (s *service) SetPasswordLinkAddress(ctx context.Context, token string, clientIP netip.Addr) (string, error) {
	link, err := s.findSetPasswordLink(ctx, token, clientIP)
	if err != nil {
		return "", err
	}
	return link.Address, nil
}

// SetPasswordFromLink implements Service.SetPasswordFromLink.
func (s *service) SetPasswordFromLink(ctx context.Context, req SetPassword) error {
	link, err := s.findSetPasswordLink(ctx, req.Token, req.ClientIP)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(req.Password) < mailadmin.MoxPasswordMinLength {
		return &mailadmin.ErrRejected{Reason: fmt.Sprintf("Use at least %d characters.", mailadmin.MoxPasswordMinLength)}
	}
	log := slog.Default().With("event", "set_password", "domain", domainOf(link.Address), "clientIP", req.ClientIP)
	bundled := s.bundledFor(domainOf(link.Address))
	if bundled == nil {
		// The domain left the bundled server since the link was sent; there
		// is no password here to set any more.
		log.InfoContext(ctx, "auth: set-password link refused: the mailbox's domain isn't on the bundled server")
		return ErrLinkInvalid
	}
	err = bundled.SetMailboxPassword(ctx, link.Address, req.Password)
	if errors.Is(err, mailadmin.ErrNotFound) {
		log.InfoContext(ctx, "auth: set-password link refused: the mailbox is gone")
		return ErrLinkInvalid
	}
	if errors.Is(err, mailadmin.ErrSystemMailbox) {
		// Turned into a system mailbox after the link went out: no password
		// of it can sign in, so the link has nothing left to do.
		log.InfoContext(ctx, "auth: set-password link refused: the mailbox is now a system mailbox")
		return ErrLinkInvalid
	}
	if err != nil {
		return err
	}

	// The password has changed; finish even if the person has gone.
	ctx = context.WithoutCancel(ctx)
	if _, err := s.store.UseAccountLink(ctx, req.Token, LinkSetPassword, s.now()); err != nil {
		log.WarnContext(ctx, "auth: password set, but the link was already used by another request", "error", err)
	}
	s.signOutHolders(ctx, log, link.Address)
	log.InfoContext(ctx, "auth: password set from a link")
	return nil
}

// signOutHolders ends the sessions and assistant connections of everyone
// holding mailbox, as a reset does: the password they keep no longer works,
// and their next sign-in stores the new one. The password has changed
// already, so a failure is only logged.
func (s *service) signOutHolders(ctx context.Context, log *slog.Logger, mailbox string) {
	holders, err := s.store.UsersHoldingMailbox(ctx, s.bundledIMAPHost, mailbox)
	if err != nil {
		log.ErrorContext(ctx, "auth: password set, but finding who holds the mailbox failed", "error", err)
		return
	}
	for _, userID := range holders {
		if err := s.EndSessions(ctx, userID); err != nil {
			log.ErrorContext(ctx, "auth: password set, but ending sessions failed", "userID", userID, "error", err)
		}
		if err := s.store.RevokeAllAssistantConnections(ctx, userID, s.now()); err != nil {
			log.ErrorContext(ctx, "auth: password set, but revoking assistant connections failed", "userID", userID, "error", err)
		}
	}
}

func setPasswordMessage(lang, mailbox, link string) SystemMessage {
	values := map[string]any{"address": mailbox}
	return SystemMessage{
		Subject: mailText(lang, "setPassword", "subject", values),
		Lead:    mailText(lang, "setPassword", "lead", values),
		Button:  mailText(lang, "setPassword", "button", nil), URL: link,
		Foot: mailText(lang, "setPassword", "foot", nil),
		Lang: lang,
	}
}
