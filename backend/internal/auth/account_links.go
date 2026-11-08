package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// LinkKind is what an emailed link does.
type LinkKind string

// The kinds of link.
const (
	LinkReset           LinkKind = "reset"
	LinkConfirmRecovery LinkKind = "confirm_recovery"
	LinkInvitation      LinkKind = "invitation"
)

// linkLifetime is how long each kind of link works.
var linkLifetime = map[LinkKind]time.Duration{
	LinkReset:           time.Hour,
	LinkConfirmRecovery: 24 * time.Hour,
	LinkInvitation:      7 * 24 * time.Hour,
}

// linkRetention is how long a used or expired link is kept before it's deleted.
const linkRetention = 30 * 24 * time.Hour

// ErrLinkInvalid means a link is unknown, used, expired or replaced by a newer
// one. They are one error, so the answer says nothing about which.
var ErrLinkInvalid = errors.New("auth: link is not valid")

// AccountLink is one emailed link. Its token is never stored.
type AccountLink struct {
	ID   string
	Kind LinkKind
	// UserID is whose link it is; empty for an invitation.
	UserID string
	// Address is the new recovery address of a confirmation, or the new
	// mailbox of an invitation.
	Address string
	// RecoveryAddress is an invitation's recovery address.
	RecoveryAddress string
	// CreatedBy is the administrator who sent an invitation.
	CreatedBy string
	ExpiresAt time.Time
	UsedAt    *time.Time
	CreatedAt time.Time
}

// newLinkToken returns a 256-bit random token, URL-safe.
func newLinkToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: link token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
