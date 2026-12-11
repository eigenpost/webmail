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
	"github.com/eigenpost/webmail/backend/internal/i18n"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

var (
	// ErrInvitationsOff means no domain can take invitations: no key, or no system mail.
	ErrInvitationsOff = errors.New("auth: invitations are not set up")
	// ErrDomainNotAllowed means the domain isn't one invitations may create mailboxes in.
	ErrDomainNotAllowed = errors.New("auth: invitations are not allowed for this domain")
	// ErrAddressTaken means the mailbox already exists.
	ErrAddressTaken = errors.New("auth: address taken")
	// ErrMailAdminKeyTooPowerful means the configured key could change other
	// accounts' passwords, so Eigenpost won't use it.
	ErrMailAdminKeyTooPowerful = errors.New("auth: the mail server key can change passwords; give it only the permissions in docs/hosting/accounts.md#preparing-stalwart")
)

// InvitationState is where an invitation stands.
type InvitationState string

// The invitation states.
const (
	InvitationPending  InvitationState = "pending"
	InvitationAccepted InvitationState = "accepted"
	InvitationExpired  InvitationState = "expired"
)

// Invitation is one invitation, as administrators see it.
type Invitation struct {
	ID              string
	Address         string
	RecoveryAddress string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	State           InvitationState
}

// InvitationFinder returns the adapter of a domain that takes invitations, nil for none.
type InvitationFinder func(domain string) MailAdmin

// WithInvitations lets administrators invite people to the domains find names,
// creating mailboxes with key. The key must be able to create mailboxes and
// nothing more; Eigenpost checks before each use.
func WithInvitations(key string, find InvitationFinder) ServiceOption {
	return func(s *service) {
		s.inviteKey = key
		s.findInvite = find
	}
}

// InvitationMailer is a SystemMailer that may have a sender of its own for
// invitations, which go to people outside and so can come from an address
// other than the one account mail comes from.
type InvitationMailer interface {
	// SendInvitationMail sends an invitation from the invitation sender when
	// there is one, else as SendSystemMail does. A failure is returned as it
	// is, never retried from the other sender.
	SendInvitationMail(ctx context.Context, to string, msg SystemMessage) error
}

// sendInvitationMail sends an invitation through the invitation sender when
// the mailer has one. Only the invitation itself: the inviter's "accepted"
// mail is account mail.
func (s *service) sendInvitationMail(ctx context.Context, to string, msg SystemMessage) error {
	if m, ok := s.mailer.(InvitationMailer); ok {
		return m.SendInvitationMail(ctx, to, msg)
	}
	return s.mailer.SendSystemMail(ctx, to, msg)
}

// invitationTarget is where an invitation creates its mailbox: the bundled
// server, which Eigenpost administers itself, or an operator's adapter, used with
// the invitations key.
type invitationTarget struct {
	bundled BundledServer
	admin   MailAdmin
}

// keyInvitations reports whether the operator set up invitations with a key.
func (s *service) keyInvitations() bool {
	return s.inviteKey != "" && s.findInvite != nil
}

// invitationTarget returns where to create a mailbox for address, or why not.
func (s *service) invitationTarget(ctx context.Context, address string) (invitationTarget, error) {
	if !s.mailOn() || (!s.keyInvitations() && s.findBundled == nil) {
		return invitationTarget{}, ErrInvitationsOff
	}
	if !s.signInAllowed(ctx, address, "") {
		return invitationTarget{}, ErrDomainNotAllowed
	}
	if bundled := s.bundledFor(domainOf(address)); bundled != nil {
		return invitationTarget{bundled: bundled}, nil
	}
	if !s.keyInvitations() {
		return invitationTarget{}, ErrDomainNotAllowed
	}
	admin := s.findInvite(domainOf(address))
	if admin == nil {
		return invitationTarget{}, ErrDomainNotAllowed
	}
	return invitationTarget{admin: admin}, nil
}

// Inviter is who starts an invitation: an administrator, at any address, or
// the operator's command, which runs on the server. Either may invite for any
// domain the operator allows.
type Inviter struct {
	AdminUserID string
	Operator    bool
}

// inviterID checks by and returns the user to record, "" for the operator.
func (s *service) inviterID(ctx context.Context, by Inviter) (string, error) {
	if by.Operator {
		return "", nil
	}
	admin, err := s.requireAdministrator(ctx, by.AdminUserID)
	if err != nil {
		return "", err
	}
	return admin.ID, nil
}

// InvitationsAvailable implements Service.InvitationsAvailable.
func (s *service) InvitationsAvailable(ctx context.Context, by Inviter) (bool, error) {
	if _, err := s.inviterID(ctx, by); err != nil {
		return false, err
	}
	return s.mailOn() && (s.keyInvitations() || s.findBundled != nil), nil
}

// CreateInvitation implements Service.CreateInvitation.
func (s *service) CreateInvitation(ctx context.Context, by Inviter, address, recoveryAddress string) (Invitation, error) {
	inviter, err := s.inviterID(ctx, by)
	if err != nil {
		return Invitation{}, err
	}
	address, err = config.NormalizeAddress(address)
	if err != nil {
		return Invitation{}, ErrInvalidAddress
	}
	recoveryAddress, err = config.NormalizeAddress(recoveryAddress)
	if err != nil || recoveryAddress == address {
		return Invitation{}, ErrInvalidAddress
	}
	target, err := s.invitationTarget(ctx, address)
	if err != nil {
		return Invitation{}, err
	}
	if _, err := s.store.FindUserBySignInAddress(ctx, address); err == nil {
		return Invitation{}, ErrAddressTaken
	} else if !errors.Is(err, ErrUserNotFound) {
		return Invitation{}, fmt.Errorf("auth: create invitation: %w", err)
	}
	domain := domainOf(address)
	taken, err := s.mailboxTaken(ctx, target, address)
	if err != nil {
		return Invitation{}, err
	}
	if taken {
		return Invitation{}, ErrAddressTaken
	}

	link, err := s.sendInvitation(ctx, inviter, address, recoveryAddress)
	if err != nil {
		return Invitation{}, err
	}
	slog.Default().InfoContext(ctx, "auth: invitation sent", "event", "invitation_created", "adminUserID", inviter, "operator", by.Operator, "domain", domain)
	return s.invitation(link), nil
}

// mailboxTaken reports whether address already has a mailbox where target
// would create it. ErrDomainNotAllowed means the server doesn't serve its domain.
func (s *service) mailboxTaken(ctx context.Context, target invitationTarget, address string) (bool, error) {
	if target.bundled != nil {
		taken, err := target.bundled.MailboxExists(ctx, address)
		if errors.Is(err, mailadmin.ErrNotFound) {
			return false, ErrDomainNotAllowed
		}
		return taken, err
	}
	key := mailadmin.APIKey(s.inviteKey)
	localPart, domain, _ := strings.Cut(address, "@")
	domainID, err := target.admin.DomainID(ctx, key, domain)
	if err != nil {
		return false, err
	}
	if domainID == "" {
		return false, ErrDomainNotAllowed
	}
	return target.admin.AccountExists(ctx, key, localPart, domainID)
}

// createMailbox creates the mailbox for address with password where target
// says: on the bundled server as its administrator, else with the invitations
// key, once the key is known to be able to do nothing more.
func (s *service) createMailbox(ctx context.Context, target invitationTarget, address, password string) error {
	if target.bundled != nil {
		err := target.bundled.CreateMailbox(ctx, address, password)
		if errors.Is(err, mailadmin.ErrNotFound) {
			return ErrDomainNotAllowed
		}
		return err
	}
	key := mailadmin.APIKey(s.inviteKey)
	power, err := target.admin.HasAccountPower(ctx, key)
	if err != nil {
		return err
	}
	if power {
		slog.Default().ErrorContext(ctx, "auth: invitation refused", "error", ErrMailAdminKeyTooPowerful)
		return ErrMailAdminKeyTooPowerful
	}
	localPart, domain, _ := strings.Cut(address, "@")
	domainID, err := target.admin.DomainID(ctx, key, domain)
	if err != nil {
		return err
	}
	if domainID == "" {
		return ErrDomainNotAllowed
	}
	return target.admin.CreateMailbox(ctx, key, localPart, domainID, password)
}

// sendInvitation stores a new invitation link, which replaces any earlier one
// for the address, and mails it to the recovery address.
func (s *service) sendInvitation(ctx context.Context, adminID, address, recoveryAddress string) (AccountLink, error) {
	token, err := newLinkToken()
	if err != nil {
		return AccountLink{}, err
	}
	link, err := s.store.CreateAccountLink(ctx, token, AccountLink{
		Kind: LinkInvitation, Address: address, RecoveryAddress: recoveryAddress, CreatedBy: adminID,
		ExpiresAt: s.now().Add(linkLifetime[LinkInvitation]),
	})
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: invitation: %w", err)
	}
	msg := invitationMessage(s.invitationLanguage(ctx, adminID, address), address, s.link(address, "/invite", token))
	msg.Account = address
	if err := s.sendInvitationMail(ctx, recoveryAddress, msg); err != nil {
		return AccountLink{}, err
	}
	return link, nil
}

func (s *service) invitation(l AccountLink) Invitation {
	state := InvitationPending
	switch {
	case l.UsedAt != nil:
		state = InvitationAccepted
	case !l.ExpiresAt.After(s.now()):
		state = InvitationExpired
	}
	return Invitation{ID: l.ID, Address: l.Address, RecoveryAddress: l.RecoveryAddress, CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt, State: state}
}

// ListInvitations implements Service.ListInvitations.
func (s *service) ListInvitations(ctx context.Context, by Inviter) ([]Invitation, error) {
	if _, err := s.inviterID(ctx, by); err != nil {
		return nil, err
	}
	links, err := s.store.ListAccountLinks(ctx, LinkInvitation)
	if err != nil {
		return nil, fmt.Errorf("auth: list invitations: %w", err)
	}
	out := make([]Invitation, 0, len(links))
	for _, l := range links {
		out = append(out, s.invitation(l))
	}
	return out, nil
}

// ResendInvitation implements Service.ResendInvitation.
func (s *service) ResendInvitation(ctx context.Context, by Inviter, id string) error {
	inviter, err := s.inviterID(ctx, by)
	if err != nil {
		return err
	}
	link, err := s.store.GetAccountLink(ctx, id, LinkInvitation)
	if err != nil {
		return err
	}
	if link.UsedAt != nil {
		return ErrLinkInvalid
	}
	if _, err := s.invitationTarget(ctx, link.Address); err != nil {
		return err
	}
	if _, err := s.sendInvitation(ctx, inviter, link.Address, link.RecoveryAddress); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: invitation sent again", "event", "invitation_created", "adminUserID", inviter, "operator", by.Operator, "domain", domainOf(link.Address))
	return nil
}

// CancelInvitation implements Service.CancelInvitation.
func (s *service) CancelInvitation(ctx context.Context, by Inviter, id string) error {
	inviter, err := s.inviterID(ctx, by)
	if err != nil {
		return err
	}
	if err := s.store.DeleteAccountLink(ctx, id, LinkInvitation); err != nil {
		return err
	}
	slog.Default().InfoContext(ctx, "auth: invitation cancelled", "event", "invitation_cancelled", "adminUserID", inviter, "operator", by.Operator)
	return nil
}

// AcceptInvitation implements Service.AcceptInvitation.
func (s *service) AcceptInvitation(ctx context.Context, token, password string, clientIP netip.Addr) (LoginResult, error) {
	attempt, wait, ok := s.linkLimit.Acquire(ipKey(clientIP))
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "link", "", wait)
	}
	link, err := s.store.FindAccountLink(ctx, token, LinkInvitation, s.now())
	if err != nil {
		return LoginResult{}, err // A failure: the attempt stays counted.
	}
	attempt.Release()
	if password == "" {
		return LoginResult{}, &mailadmin.ErrRejected{Reason: "Enter a password."}
	}
	target, err := s.invitationTarget(ctx, link.Address)
	if err != nil {
		return LoginResult{}, err
	}
	domain := domainOf(link.Address)
	err = s.createMailbox(ctx, target, link.Address, password)
	retry := errors.Is(err, mailadmin.ErrAddressTaken)
	if err != nil && !retry {
		return LoginResult{}, err
	}
	// A retry of an acceptance that created the mailbox and then couldn't sign
	// in finds it taken: the person's own password still opens it.
	result, err := s.Login(ctx, LoginRequest{Email: link.Address, Password: password, ClientIP: clientIP})
	if err != nil {
		if retry && errors.Is(err, ErrInvalidCredentials) {
			return LoginResult{}, ErrAddressTaken
		}
		return LoginResult{}, err
	}

	ctx = context.WithoutCancel(ctx)
	log := slog.Default().With("event", "invitation_accepted", "userID", result.Session.UserID, "domain", domain, "clientIP", clientIP)
	if err := s.store.SetRecoveryAddress(ctx, result.Session.UserID, link.RecoveryAddress); err != nil {
		log.ErrorContext(ctx, "auth: invitation accepted, but saving the recovery address failed", "error", err)
	}
	if _, err := s.store.UseAccountLink(ctx, token, LinkInvitation, s.now()); err != nil {
		log.WarnContext(ctx, "auth: invitation accepted, but the link was already used by another request", "error", err)
	} else {
		s.tellInviter(ctx, log, link)
	}
	log.InfoContext(ctx, "auth: invitation accepted")
	return result, nil
}

// tellInviter mails the administrator who sent an invitation that it was
// accepted. The operator's command leaves no inviter, and someone who is no
// longer an administrator isn't told. The mailbox exists already, so a failure
// is only logged.
func (s *service) tellInviter(ctx context.Context, log *slog.Logger, link AccountLink) {
	if link.CreatedBy == "" || !s.mailOn() {
		return
	}
	admin, err := s.store.GetUserByID(ctx, link.CreatedBy)
	switch {
	case errors.Is(err, ErrUserNotFound):
		return
	case err != nil:
		log.ErrorContext(ctx, "auth: inviter not told of the acceptance", "adminUserID", link.CreatedBy, "error", err)
		return
	case !admin.IsAdministrator:
		return
	case admin.SignInAddress == nil:
		log.WarnContext(ctx, "auth: inviter not told of the acceptance: no sign-in address yet", "adminUserID", link.CreatedBy)
		return
	}
	// The administrator reads this one, so their choice decides, not the
	// brand of the mailbox they invited.
	msg := invitationAcceptedMessage(i18n.Choose(s.preferredLanguage(ctx, admin.ID), ""), link.Address)
	msg.Account = link.Address
	if err := s.mailer.SendSystemMail(ctx, *admin.SignInAddress, msg); err != nil {
		log.ErrorContext(ctx, "auth: inviter not told of the acceptance", "adminUserID", link.CreatedBy, "error", err)
	}
}
