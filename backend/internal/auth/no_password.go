package auth

import (
	"context"
	"fmt"
)

// HasPassword implements Service.HasPassword: a User whose primary account
// signs in through Google or Microsoft has no Eigenpost password; the provider
// holds it.
func (s *service) HasPassword(ctx context.Context, userID string) (bool, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("auth: has password: %w", err)
	}
	return s.userHasPassword(ctx, user)
}

func (s *service) userHasPassword(ctx context.Context, user User) (bool, error) {
	if user.PrimaryAccountID == "" {
		return true, nil
	}
	primary, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return false, fmt.Errorf("auth: has password: %w", err)
	}
	return !primary.IsProvider(), nil
}

// requireHasPassword is ErrNoPassword for a User without a password, before
// anything about changing, resetting or recovering one is done.
func (s *service) requireHasPassword(ctx context.Context, userID string) error {
	has, err := s.HasPassword(ctx, userID)
	if err != nil {
		return err
	}
	if !has {
		return ErrNoPassword
	}
	return nil
}
