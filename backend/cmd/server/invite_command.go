package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/brand"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

const inviteUsage = `usage:
  eigenpost invite <new-mailbox> <their-current-email>
  eigenpost invites
  eigenpost invite-resend <id>
  eigenpost invite-cancel <id>
`

func isInviteCommand(name string) bool {
	switch name {
	case "invite", "invites", "invite-resend", "invite-cancel":
		return true
	}
	return false
}

// inviteService is what the command needs from the auth service.
type inviteService interface {
	CreateInvitation(ctx context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error)
	ListInvitations(ctx context.Context, by auth.Inviter) ([]auth.Invitation, error)
	ResendInvitation(ctx context.Context, by auth.Inviter, id string) error
	CancelInvitation(ctx context.Context, by auth.Inviter, id string) error
}

// runInviteCommand connects to what the server uses and runs one command.
func runInviteCommand(args []string, stdout, stderr io.Writer) int {
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg, err := loadOperatorConfig(logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "invalid operator configuration: %v\n", err)
		return 1
	}
	bundled, err := newBundled(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	resolver := discovery.New(cfg, append([]discovery.Option{discovery.WithLogger(logger)}, bundled.resolverOptions()...)...)
	bundled.firstRefresh(resolver, logger)
	dialFor := dialPolicy(cfg, discovery.NewSafeDialer(nil).DialContext)
	keyring, err := secrets.FromEnv()
	if err != nil {
		fmt.Fprintf(stderr, "could not load the keyset: %v\n", err)
		return 1
	}
	// The admin app's settings, the sender of the invitation among them, apply
	// here as in the server.
	operatorSettings := settings.NewStore(cfg, keyring)
	// The invitation is sent in the invited person's brand, read once the database is open.
	brands := brand.NewStore(cfg)
	domainSenders := bundled.domainSender()
	pool, service, _, _, _, ok := setupAuth(logger, keyring, resolver, append(accountAccessOptions(cfg, dialFor, logger, brands.BrandForPerson, operatorSettings, domainSenders), bundled.authOptions(resolver)...)...)
	if !ok {
		fmt.Fprintln(stderr, "could not reach the database (EIGENPOST_DATABASE_URL, EIGENPOST_MASTER_KEY)")
		return 1
	}
	defer pool.Close()
	domainSenders.useChecks(&mailadmin.PostgresChecks{Pool: pool})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := operatorSettings.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		fmt.Fprintf(stderr, "could not read the admin app's settings: %v\n", err)
		return 1
	}
	if err := brands.Open(ctx, &brand.PostgresRows{Pool: pool}); err != nil {
		fmt.Fprintf(stderr, "could not read the brands: %v\n", err)
		return 1
	}
	return inviteCommand(ctx, service, args, stdout, stderr)
}

// inviteCommand runs one command as the operator, who may invite for any domain
// the configuration allows.
func inviteCommand(ctx context.Context, service inviteService, args []string, stdout, stderr io.Writer) int {
	operator := auth.Inviter{Operator: true}
	var err error
	switch {
	case args[0] == "invite" && len(args) == 3:
		var invitation auth.Invitation
		if invitation, err = service.CreateInvitation(ctx, operator, args[1], args[2]); err == nil {
			fmt.Fprintf(stdout, "invitation for %s sent to %s, valid until %s\n", invitation.Address, invitation.RecoveryAddress, invitation.ExpiresAt.Format(time.RFC1123))
		}
	case args[0] == "invites" && len(args) == 1:
		var list []auth.Invitation
		if list, err = service.ListInvitations(ctx, operator); err == nil {
			for _, i := range list {
				fmt.Fprintf(stdout, "%s  %-8s  %s -> %s\n", i.ID, i.State, i.Address, i.RecoveryAddress)
			}
		}
	case args[0] == "invite-resend" && len(args) == 2:
		if err = service.ResendInvitation(ctx, operator, args[1]); err == nil {
			fmt.Fprintln(stdout, "sent again; the old link no longer works")
		}
	case args[0] == "invite-cancel" && len(args) == 2:
		if err = service.CancelInvitation(ctx, operator, args[1]); err == nil {
			fmt.Fprintln(stdout, "cancelled")
		}
	default:
		fmt.Fprint(stderr, inviteUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, inviteErrorText(err))
		return 1
	}
	return 0
}

func inviteErrorText(err error) string {
	var unavailable *mailadmin.ErrUnavailable
	switch {
	case errors.Is(err, auth.ErrInvitationsOff):
		return "invitations aren't set up: they need systemMail, EIGENPOST_MAIL_ADMIN_KEY and manage.invitations (docs/hosting/accounts.md#invitations)"
	case errors.Is(err, auth.ErrDomainNotAllowed):
		return "this domain can't take invitations: check manage.invitations, the sign-in lists, and that the mail server hosts it"
	case errors.Is(err, auth.ErrAddressTaken):
		return "that mailbox already exists"
	case errors.Is(err, auth.ErrInvalidAddress):
		return "use a valid mailbox, and a current email outside it"
	case errors.Is(err, auth.ErrLinkInvalid):
		return "no such invitation"
	case errors.Is(err, mailadmin.ErrForbidden):
		return "the mail server refused the key: check its permissions (docs/hosting/accounts.md#preparing-stalwart)"
	case errors.As(err, &unavailable):
		return "the mail server didn't answer: " + err.Error()
	default:
		return err.Error()
	}
}
