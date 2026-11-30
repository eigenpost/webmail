package auth

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// requireAdministrator resolves adminUserID and confirms it currently has
// the administrator role, per the Recovery Action Record's
// rule ("AdministratorUserID MUST reference a User with
// IsAdministrator = true at the time of the action, enforced in the service
// layer, not just the schema") -- re-verified here rather than trusted from
// the caller. Any lookup failure is
// treated the same as "not an administrator", since a caller this package
// cannot resolve to a real, currently-privileged User has no business
// performing an administrator-only action.
func (s *service) requireAdministrator(ctx context.Context, adminUserID string) (User, error) {
	admin, err := s.store.GetUserByID(ctx, adminUserID)
	if err != nil || !admin.IsAdministrator {
		return User{}, ErrNotAdministrator
	}
	return admin, nil
}

// AdminDisableTwoFactor implements Service.AdminDisableTwoFactor:
// re-verifies adminUserID's administrator role
// (requireAdministrator) before doing anything else, then reuses
// DisableTwoFactor's own "clear the Two-Factor Credential" logic for
// targetUserID rather than duplicating it (no parallel credential-clearing
// path). On success, also invalidates every Session currently held by
// targetUserID (a recovery action should invalidate sessions that might have
// been established under compromised circumstances) and records a Recovery
// Action Record as the last step, so the audit trail is only ever
// written once the action has actually taken effect.
func (s *service) AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return err
	}

	if _, err := s.store.GetUserByID(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: target user: %w", err)
	}

	if err := s.clearTwoFactor(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: %w", err)
	}
	s.sendTwoFactorOffNotice(ctx, targetUserID)

	if err := s.store.DeleteSessionsForUser(ctx, targetUserID); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: invalidate sessions: %w", err)
	}

	if _, err := s.store.InsertRecoveryActionRecord(ctx, RecoveryActionRecord{
		AdministratorUserID: adminUserID,
		AffectedUserID:      targetUserID,
		Action:              RecoveryActionDisableTwoFactor,
	}); err != nil {
		return fmt.Errorf("auth: admin disable two-factor: record recovery action: %w", err)
	}

	return nil
}

// ListRecoveryActions implements Service.ListRecoveryActions:
// restricted to administrators (requireAdministrator), same
// re-verification rule as AdminDisableTwoFactor.
func (s *service) ListRecoveryActions(ctx context.Context, adminUserID string) ([]RecoveryActionRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return nil, err
	}

	records, err := s.store.ListRecoveryActionRecords(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: list recovery actions: %w", err)
	}
	return records, nil
}

// WithBootstrapAdmin makes address an administrator when it signs in, so a
// fresh install's first person gets the role without a restart. The server
// also promotes it at start, for an address that signed in before.
func WithBootstrapAdmin(address string) ServiceOption {
	return func(s *service) { s.bootstrapAdmin = strings.ToLower(strings.TrimSpace(address)) }
}

// promoteBootstrapAdmin gives the bootstrap address its role as it signs in.
func (s *service) promoteBootstrapAdmin(ctx context.Context, user User) (User, error) {
	if s.bootstrapAdmin == "" || user.IsAdministrator || user.SignInAddress == nil || *user.SignInAddress != s.bootstrapAdmin {
		return user, nil
	}
	promoted, err := s.store.PromoteAdministratorByAddress(ctx, s.bootstrapAdmin)
	if err != nil {
		return User{}, fmt.Errorf("auth: promote the bootstrap administrator: %w", err)
	}
	if promoted {
		user.IsAdministrator = true
		slog.Default().InfoContext(ctx, "auth: the bootstrap address signed in and is an administrator now", "event", "bootstrap_admin_promoted", "userID", user.ID)
	}
	return user, nil
}

// administratorsOnlyKey marks a sign-in that only administrators may finish.
type administratorsOnlyKey struct{}

// AdministratorsOnly marks ctx's sign-in as one only administrators may
// finish: the admin app's. Login and CompleteTwoFactorLogin then answer
// anyone else ErrNotAdministrator before any session or pending sign-in
// exists. A request-scoped mark rather than a parameter, since it is the
// request's host that decides.
func AdministratorsOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, administratorsOnlyKey{}, true)
}

// IsAdministratorsOnly reports whether ctx carries AdministratorsOnly's mark.
func IsAdministratorsOnly(ctx context.Context) bool {
	only, _ := ctx.Value(administratorsOnlyKey{}).(bool)
	return only
}

// RequireAdministrator implements Service.RequireAdministrator.
func (s *service) RequireAdministrator(ctx context.Context, userID string) error {
	_, err := s.requireAdministrator(ctx, userID)
	return err
}

// LastAdministratorMailbox implements Service.LastAdministratorMailbox.
func (s *service) LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error) {
	admin, err := s.requireAdministrator(ctx, adminUserID)
	if err != nil {
		return false, err
	}
	if admin.SignInAddress == nil || !strings.EqualFold(*admin.SignInAddress, strings.TrimSpace(address)) {
		return false, nil
	}
	n, err := s.store.CountAdministrators(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: last administrator: %w", err)
	}
	return n <= 1, nil
}

// ListUsers implements Service.ListUsers.
func (s *service) ListUsers(ctx context.Context, adminUserID string) ([]UserSummary, error) {
	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return nil, err
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: list users: %w", err)
	}
	slices.SortFunc(users, func(a, b UserSummary) int {
		if a.IsAdministrator != b.IsAdministrator {
			if a.IsAdministrator {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.Address, b.Address), strings.Compare(a.ID, b.ID))
	})
	return users, nil
}

// SetAdministrator implements Service.SetAdministrator.
func (s *service) SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (User, error) {
	if _, err := s.requireAdministrator(ctx, adminUserID); err != nil {
		return User{}, err
	}
	if err := s.store.SetAdministrator(ctx, targetUserID, administrator); err != nil {
		return User{}, fmt.Errorf("auth: set administrator: %w", err)
	}
	target, err := s.store.GetUserByID(ctx, targetUserID)
	if err != nil {
		return User{}, fmt.Errorf("auth: set administrator: %w", err)
	}
	return target, nil
}
