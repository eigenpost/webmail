package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// AssistantPermission is what an assistant connection may do with the
// accounts it was granted.
type AssistantPermission string

// The permissions: read mail, or read mail and write drafts.
const (
	AssistantPermissionRead  AssistantPermission = "read"
	AssistantPermissionDraft AssistantPermission = "draft"
)

// AssistantOrigin is how a connection was made.
type AssistantOrigin string

// The origins: a secret made in Settings, or signing in from a web assistant.
const (
	AssistantOriginSecret AssistantOrigin = "secret"
	AssistantOriginSignIn AssistantOrigin = "sign_in"
)

// AssistantOutcome is how one assistant call ended.
type AssistantOutcome string

// The outcomes of a call.
const (
	AssistantOK      AssistantOutcome = "ok"
	AssistantRefused AssistantOutcome = "refused"
	AssistantFailed  AssistantOutcome = "failed"
)

const (
	// AssistantSecretPrefix starts every connection secret, so people and
	// secret scanners can tell what it is. A stored name kept from before the
	// rename: secrets already handed out start with it.
	AssistantSecretPrefix = "imapio_ac_"
	// MaxAssistantName is the longest name, in characters, after trimming.
	MaxAssistantName = 80
	// AssistantActivityPageSize is how many activity entries one page holds.
	AssistantActivityPageSize = 50
	// assistantTouchInterval is how often, at most, last used is written, so a
	// busy assistant doesn't write a row on every call.
	assistantTouchInterval = time.Minute
)

// assistantSecretPattern is the shape of a secret: the prefix and 32 random
// bytes in unpadded base64url.
var assistantSecretPattern = regexp.MustCompile(`^` + AssistantSecretPrefix + `[A-Za-z0-9_-]{43}$`)

var (
	// ErrAssistantNotFound means the connection doesn't exist or isn't the
	// caller's; the two are one error so its existence never leaks.
	ErrAssistantNotFound = errors.New("auth: assistant connection not found")
	// ErrInvalidAssistantName means the name is empty or longer than
	// MaxAssistantName characters after trimming.
	ErrInvalidAssistantName = errors.New("auth: assistant name must be 1 to 80 characters")
	// ErrInvalidAssistantPermission means the permission is neither read nor draft.
	ErrInvalidAssistantPermission = errors.New("auth: assistant permission must be read or draft")
	// ErrInvalidAssistantAccounts means no account was given, or one isn't the
	// person's own.
	ErrInvalidAssistantAccounts = errors.New("auth: assistant accounts must be at least one of the person's own accounts")
	// ErrAssistantRevoked means the connection was revoked: it can't be used,
	// and its accounts and permission can't change.
	ErrAssistantRevoked = errors.New("auth: assistant connection revoked")
	// ErrAssistantSecretInvalid means a secret is malformed or belongs to no
	// connection.
	ErrAssistantSecretInvalid = errors.New("auth: assistant secret not valid")
	// ErrAssistantDraftNotFound means no connection wrote a draft with that UID.
	ErrAssistantDraftNotFound = errors.New("auth: assistant draft not found")
)

// AssistantConnection is one assistant's credential. The secret is never
// kept, only its hash.
type AssistantConnection struct {
	ID         string
	UserID     string
	Name       string
	Permission AssistantPermission
	Origin     AssistantOrigin
	// ClientID is the web assistant's client id, "" unless Origin is sign_in.
	ClientID string
	// AccountIDs are the granted accounts, sorted.
	AccountIDs []string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// Revoked reports whether the connection was revoked.
func (c AssistantConnection) Revoked() bool { return c.RevokedAt != nil }

// Granted reports whether the connection may use accountID.
func (c AssistantConnection) Granted(accountID string) bool {
	return slices.Contains(c.AccountIDs, accountID)
}

// CanDraft reports whether the connection may write drafts.
func (c AssistantConnection) CanDraft() bool { return c.Permission == AssistantPermissionDraft }

// NewAssistant is what a new connection is made from.
type NewAssistant struct {
	Name       string
	Permission AssistantPermission
	AccountIDs []string
	// Origin defaults to secret; ClientID is kept only for sign_in.
	Origin   AssistantOrigin
	ClientID string
}

// AssistantChange is an edit of a connection; a nil field stays as it is.
type AssistantChange struct {
	Name       *string
	Permission *AssistantPermission
	AccountIDs *[]string
}

// AssistantActivity is one call an assistant made. It holds no mail content.
type AssistantActivity struct {
	ID           int64
	ConnectionID string
	At           time.Time
	Tool         string
	// AccountID and Folder are "" when the call named none.
	AccountID string
	Folder    string
	// Count is how many messages the call returned, nil when it returns none.
	Count *int
	// DraftUID is the draft the call wrote, nil when it wrote none.
	DraftUID *uint32
	Outcome  AssistantOutcome
	// Reason says why a call was refused or failed, such as rate or account.
	Reason string
}

// AssistantActivityPage is one page of a connection's activity, newest
// first. Next is the cursor for the following page, 0 when there is none.
type AssistantActivityPage struct {
	Entries []AssistantActivity
	Next    int64
}

// AssistantDraft is a draft a connection wrote, by where it is on the mail
// server. An edit in the app saves a new UID, after which the draft is no
// longer the assistant's.
type AssistantDraft struct {
	ConnectionID string
	// ConnectionName is filled in when read back, for the "draft by" marker.
	ConnectionName string
	AccountID      string
	Folder         string
	UIDValidity    uint32
	UID            uint32
	MessageID      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AssistantStore keeps assistant connections, their grants, activity and
// drafts. *PostgresStore implements it. Every method about a person's data
// is scoped by their user ID in the query, except the secret lookup, which
// is how the person is found.
type AssistantStore interface {
	// CreateAssistantConnection stores c (ID, timestamps and LastUsedAt are
	// set by the store) with its grants under secretHash, in one step. An
	// account ID that isn't c.UserID's is ErrInvalidAssistantAccounts, and
	// nothing is stored.
	CreateAssistantConnection(ctx context.Context, c AssistantConnection, secretHash []byte) (AssistantConnection, error)
	// ListAssistantConnections returns userID's connections, oldest first.
	ListAssistantConnections(ctx context.Context, userID string) ([]AssistantConnection, error)
	// GetAssistantConnection returns userID's connection id, else
	// ErrAssistantNotFound.
	GetAssistantConnection(ctx context.Context, userID, id string) (AssistantConnection, error)
	// FindAssistantBySecretHash returns the active connection with
	// secretHash: ErrAssistantRevoked for a revoked one, without it, and
	// ErrAssistantNotFound when none has it.
	FindAssistantBySecretHash(ctx context.Context, secretHash []byte) (AssistantConnection, error)
	// UpdateAssistantConnection applies change to userID's connection id in
	// one step: ErrAssistantNotFound, ErrInvalidAssistantAccounts, or
	// ErrAssistantRevoked when a revoked connection's accounts or permission
	// would change. The name and permission are already checked.
	UpdateAssistantConnection(ctx context.Context, userID, id string, change AssistantChange) (AssistantConnection, error)
	// RevokeAssistantConnection marks userID's connection id revoked at at;
	// one already revoked keeps its first time. ErrAssistantNotFound.
	RevokeAssistantConnection(ctx context.Context, userID, id string, at time.Time) (AssistantConnection, error)
	// RevokeAllAssistantConnections revokes every connection of userID not
	// already revoked.
	RevokeAllAssistantConnections(ctx context.Context, userID string, at time.Time) error
	// DeleteAssistantConnection removes userID's connection id with its
	// grants, activity and draft rows. ErrAssistantNotFound.
	DeleteAssistantConnection(ctx context.Context, userID, id string) error
	// TouchAssistantConnection sets last used to at, unless it was set less
	// than a minute before at, so concurrent calls write it once.
	TouchAssistantConnection(ctx context.Context, userID, id string, at time.Time) error

	// AppendAssistantActivity records one call.
	AppendAssistantActivity(ctx context.Context, entry AssistantActivity) error
	// ListAssistantActivity returns up to limit entries of userID's
	// connection id with an ID below before (0 for the newest), newest first.
	ListAssistantActivity(ctx context.Context, userID, id string, before int64, limit int) ([]AssistantActivity, error)
	// PruneAssistantActivity deletes every entry from before cutoff and
	// returns how many.
	PruneAssistantActivity(ctx context.Context, cutoff time.Time) (int64, error)

	// InsertAssistantDraft records a draft userID's connection wrote. The
	// connection must be userID's, else ErrAssistantNotFound.
	InsertAssistantDraft(ctx context.Context, userID string, d AssistantDraft) error
	// FindAssistantDraft returns the row for that draft among userID's
	// connections, else ErrAssistantDraftNotFound.
	FindAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) (AssistantDraft, error)
	// MoveAssistantDraft points the row at the draft's new UID and
	// Message-ID after it was replaced. ErrAssistantDraftNotFound.
	MoveAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, oldUID, newUID uint32, messageID string) error
	// DeleteAssistantDraft removes the row; one already gone is not an error.
	DeleteAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) error
	// ListAssistantDrafts returns the rows of userID's connections for
	// accountID, with each connection's name.
	ListAssistantDrafts(ctx context.Context, userID, accountID string) ([]AssistantDraft, error)
}

// Assistants manages assistant connections: making, listing, editing and
// revoking them, checking a secret, and the activity log and draft rows the
// assistant endpoint keeps. It is safe for concurrent use.
type Assistants struct {
	store AssistantStore
	now   func() time.Time
}

// NewAssistants returns an Assistants keeping its rows in store.
func NewAssistants(store AssistantStore) *Assistants {
	return &Assistants{store: store, now: time.Now}
}

// NewAssistantSecret returns a new connection secret and the hash stored for it.
func NewAssistantSecret() (secret string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("auth: assistant secret: %w", err)
	}
	secret = AssistantSecretPrefix + base64.RawURLEncoding.EncodeToString(b)
	return secret, HashAssistantSecret(secret), nil
}

// HashAssistantSecret is what is kept of a secret. It is 256 random bits, so
// a fast hash is enough: nobody can work back from it.
func HashAssistantSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// cleanAssistantName trims name and checks its length in characters.
func cleanAssistantName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxAssistantName {
		return "", ErrInvalidAssistantName
	}
	return name, nil
}

func checkAssistantPermission(p AssistantPermission) error {
	if p != AssistantPermissionRead && p != AssistantPermissionDraft {
		return ErrInvalidAssistantPermission
	}
	return nil
}

// cleanAssistantAccounts sorts the IDs and drops repeats; none at all is
// refused here, ownership by the store.
func cleanAssistantAccounts(ids []string) ([]string, error) {
	out := slices.Clone(ids)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 || out[0] == "" {
		return nil, ErrInvalidAssistantAccounts
	}
	return out, nil
}

// Create makes a connection for userID and returns it with its secret, the
// only time the secret is given out. ErrInvalidAssistantName,
// ErrInvalidAssistantPermission or ErrInvalidAssistantAccounts.
func (a *Assistants) Create(ctx context.Context, userID string, req NewAssistant) (AssistantConnection, string, error) {
	name, err := cleanAssistantName(req.Name)
	if err != nil {
		return AssistantConnection{}, "", err
	}
	if err := checkAssistantPermission(req.Permission); err != nil {
		return AssistantConnection{}, "", err
	}
	accounts, err := cleanAssistantAccounts(req.AccountIDs)
	if err != nil {
		return AssistantConnection{}, "", err
	}
	origin, clientID := req.Origin, ""
	switch origin {
	case "":
		origin = AssistantOriginSecret
	case AssistantOriginSecret:
	case AssistantOriginSignIn:
		clientID = req.ClientID
	default:
		return AssistantConnection{}, "", fmt.Errorf("auth: create assistant: unknown origin %q", origin)
	}
	secret, hash, err := NewAssistantSecret()
	if err != nil {
		return AssistantConnection{}, "", err
	}
	c, err := a.store.CreateAssistantConnection(ctx, AssistantConnection{
		UserID: userID, Name: name, Permission: req.Permission, Origin: origin, ClientID: clientID, AccountIDs: accounts,
	}, hash)
	if err != nil {
		return AssistantConnection{}, "", fmt.Errorf("auth: create assistant: %w", err)
	}
	return c, secret, nil
}

// List returns userID's connections, oldest first.
func (a *Assistants) List(ctx context.Context, userID string) ([]AssistantConnection, error) {
	cs, err := a.store.ListAssistantConnections(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: list assistants: %w", err)
	}
	return cs, nil
}

// Get returns userID's connection id, else ErrAssistantNotFound.
func (a *Assistants) Get(ctx context.Context, userID, id string) (AssistantConnection, error) {
	c, err := a.store.GetAssistantConnection(ctx, userID, id)
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: get assistant: %w", err)
	}
	return c, nil
}

// Update renames a connection or changes its accounts or permission. A
// revoked connection can only be renamed: changing the others is
// ErrAssistantRevoked. ErrAssistantNotFound and the Create validation errors.
func (a *Assistants) Update(ctx context.Context, userID, id string, change AssistantChange) (AssistantConnection, error) {
	if change.Name != nil {
		name, err := cleanAssistantName(*change.Name)
		if err != nil {
			return AssistantConnection{}, err
		}
		change.Name = &name
	}
	if change.Permission != nil {
		if err := checkAssistantPermission(*change.Permission); err != nil {
			return AssistantConnection{}, err
		}
	}
	if change.AccountIDs != nil {
		accounts, err := cleanAssistantAccounts(*change.AccountIDs)
		if err != nil {
			return AssistantConnection{}, err
		}
		change.AccountIDs = &accounts
	}
	c, err := a.store.UpdateAssistantConnection(ctx, userID, id, change)
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: update assistant: %w", err)
	}
	return c, nil
}

// applyAssistantChange is the edit both stores make, on an already validated
// change: a revoked connection keeps its accounts and permission.
func applyAssistantChange(c AssistantConnection, change AssistantChange) (AssistantConnection, error) {
	if c.Revoked() {
		if change.Permission != nil && *change.Permission != c.Permission {
			return AssistantConnection{}, ErrAssistantRevoked
		}
		if change.AccountIDs != nil && !slices.Equal(*change.AccountIDs, c.AccountIDs) {
			return AssistantConnection{}, ErrAssistantRevoked
		}
	}
	if change.Name != nil {
		c.Name = *change.Name
	}
	if change.Permission != nil {
		c.Permission = *change.Permission
	}
	if change.AccountIDs != nil {
		c.AccountIDs = slices.Clone(*change.AccountIDs)
	}
	return c, nil
}

// Revoke ends a connection for good; revoking twice is not an error.
// ErrAssistantNotFound.
func (a *Assistants) Revoke(ctx context.Context, userID, id string) (AssistantConnection, error) {
	c, err := a.store.RevokeAssistantConnection(ctx, userID, id, a.now())
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: revoke assistant: %w", err)
	}
	return c, nil
}

// Delete removes a connection with its activity and draft rows; the drafts
// stay on the mail server as ordinary drafts. ErrAssistantNotFound.
func (a *Assistants) Delete(ctx context.Context, userID, id string) error {
	if err := a.store.DeleteAssistantConnection(ctx, userID, id); err != nil {
		return fmt.Errorf("auth: delete assistant: %w", err)
	}
	return nil
}

// Authenticate returns the active connection a secret belongs to, with its
// user and grants: ErrAssistantSecretInvalid for a malformed or unknown
// secret, ErrAssistantRevoked for a revoked one. It records the use at most
// once a minute.
func (a *Assistants) Authenticate(ctx context.Context, secret string) (AssistantConnection, error) {
	if !assistantSecretPattern.MatchString(secret) {
		return AssistantConnection{}, ErrAssistantSecretInvalid
	}
	c, err := a.store.FindAssistantBySecretHash(ctx, HashAssistantSecret(secret))
	switch {
	case errors.Is(err, ErrAssistantNotFound):
		return AssistantConnection{}, ErrAssistantSecretInvalid
	case err != nil:
		return AssistantConnection{}, fmt.Errorf("auth: assistant authenticate: %w", err)
	}
	now := a.now()
	if c.LastUsedAt == nil || now.Sub(*c.LastUsedAt) >= assistantTouchInterval {
		// The call is allowed either way; a missed write only makes last used
		// older than it is.
		if err := a.store.TouchAssistantConnection(ctx, c.UserID, c.ID, now); err != nil {
			slog.Default().WarnContext(ctx, "auth: assistant last used not recorded", "connectionID", c.ID, "error", err)
		} else {
			c.LastUsedAt = &now
		}
	}
	return c, nil
}

// Record appends one call to the connection's activity; a zero At is now.
func (a *Assistants) Record(ctx context.Context, entry AssistantActivity) error {
	if entry.At.IsZero() {
		entry.At = a.now()
	}
	if err := a.store.AppendAssistantActivity(ctx, entry); err != nil {
		return fmt.Errorf("auth: record assistant activity: %w", err)
	}
	return nil
}

// Activity returns one page of userID's connection id's activity, newest
// first, with entries below before (0 for the newest). ErrAssistantNotFound.
func (a *Assistants) Activity(ctx context.Context, userID, id string, before int64) (AssistantActivityPage, error) {
	if _, err := a.store.GetAssistantConnection(ctx, userID, id); err != nil {
		return AssistantActivityPage{}, fmt.Errorf("auth: assistant activity: %w", err)
	}
	// One more than a page says whether another page follows.
	entries, err := a.store.ListAssistantActivity(ctx, userID, id, before, AssistantActivityPageSize+1)
	if err != nil {
		return AssistantActivityPage{}, fmt.Errorf("auth: assistant activity: %w", err)
	}
	page := AssistantActivityPage{Entries: entries}
	if len(entries) > AssistantActivityPageSize {
		page.Entries = entries[:AssistantActivityPageSize]
		page.Next = page.Entries[AssistantActivityPageSize-1].ID
	}
	return page, nil
}

// PruneActivity deletes activity older than keep and returns how many entries.
func (a *Assistants) PruneActivity(ctx context.Context, keep time.Duration) (int64, error) {
	n, err := a.store.PruneAssistantActivity(ctx, a.now().Add(-keep))
	if err != nil {
		return 0, fmt.Errorf("auth: prune assistant activity: %w", err)
	}
	return n, nil
}

// RecordDraft remembers that userID's connection d.ConnectionID wrote a draft.
func (a *Assistants) RecordDraft(ctx context.Context, userID string, d AssistantDraft) error {
	if err := a.store.InsertAssistantDraft(ctx, userID, d); err != nil {
		return fmt.Errorf("auth: record assistant draft: %w", err)
	}
	return nil
}

// FindDraft returns which of userID's connections wrote the draft at that
// UID, else ErrAssistantDraftNotFound.
func (a *Assistants) FindDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) (AssistantDraft, error) {
	d, err := a.store.FindAssistantDraft(ctx, userID, accountID, folder, uidValidity, uid)
	if err != nil {
		return AssistantDraft{}, fmt.Errorf("auth: find assistant draft: %w", err)
	}
	return d, nil
}

// MoveDraft follows a draft the assistant replaced to its new UID.
// ErrAssistantDraftNotFound.
func (a *Assistants) MoveDraft(ctx context.Context, userID, accountID, folder string, uidValidity, oldUID, newUID uint32, messageID string) error {
	if err := a.store.MoveAssistantDraft(ctx, userID, accountID, folder, uidValidity, oldUID, newUID, messageID); err != nil {
		return fmt.Errorf("auth: move assistant draft: %w", err)
	}
	return nil
}

// ForgetDraft drops the row of a draft that is gone or no longer the assistant's.
func (a *Assistants) ForgetDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) error {
	if err := a.store.DeleteAssistantDraft(ctx, userID, accountID, folder, uidValidity, uid); err != nil {
		return fmt.Errorf("auth: forget assistant draft: %w", err)
	}
	return nil
}

// Drafts returns the drafts userID's connections wrote in accountID, for the
// "draft by" marker.
func (a *Assistants) Drafts(ctx context.Context, userID, accountID string) ([]AssistantDraft, error) {
	ds, err := a.store.ListAssistantDrafts(ctx, userID, accountID)
	if err != nil {
		return nil, fmt.Errorf("auth: list assistant drafts: %w", err)
	}
	return ds, nil
}
