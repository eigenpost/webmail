// Package devicesetup keeps the links that set up an iPhone, iPad or Mac and
// closes them: each hands over one configuration profile the mail server built
// around a new app password, for a few minutes only, and an app password whose
// link closed unused is removed again.
package devicesetup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// LinkOpen is how long a link opens after it was made: enough to scan the
	// code and install, short enough that a photographed code is soon worthless.
	LinkOpen = 10 * time.Minute
	// RetryOpen is how long a link still opens after its first download: a
	// retry on the same device, not time to set up a second one.
	RetryOpen = 2 * time.Minute
)

// ErrNotFound is a link that doesn't exist, or no longer.
var ErrNotFound = errors.New("devicesetup: no such link")

// Link is one device setup link, named by the SHA-256 of its token.
type Link struct {
	UserID    string
	AccountID string
	// AppPasswordID is the app password the profile holds.
	AppPasswordID int64
	// ProfileSealed is the profile, sealed by whoever made the link; the store
	// never sees it in the clear.
	ProfileSealed []byte
	// Domain names the downloaded file.
	Domain    string
	CreatedAt time.Time
	// FirstDownloadAt is zero until the profile is first downloaded.
	FirstDownloadAt time.Time
}

// OpenAt reports whether the link still hands out its profile at now.
func (l Link) OpenAt(now time.Time) bool {
	if !now.Before(l.CreatedAt.Add(LinkOpen)) {
		return false
	}
	return l.FirstDownloadAt.IsZero() || now.Before(l.FirstDownloadAt.Add(RetryOpen))
}

// Store keeps the links in Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore keeps links in pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Create keeps a new link under tokenHash.
func (s *Store) Create(ctx context.Context, tokenHash []byte, l Link) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO device_setup_links (token_hash, user_id, account_id, app_password_id, profile_encrypted, domain, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		tokenHash, l.UserID, l.AccountID, l.AppPasswordID, l.ProfileSealed, l.Domain, l.CreatedAt)
	if err != nil {
		return fmt.Errorf("devicesetup: creating a link: %w", err)
	}
	return nil
}

// Get reads the link under tokenHash, ErrNotFound when there is none. It says
// nothing of whether the link still opens: see Link.OpenAt.
func (s *Store) Get(ctx context.Context, tokenHash []byte) (Link, error) {
	var l Link
	var first *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT user_id, account_id, app_password_id, profile_encrypted, domain, created_at, first_download_at
		FROM device_setup_links WHERE token_hash = $1`, tokenHash).
		Scan(&l.UserID, &l.AccountID, &l.AppPasswordID, &l.ProfileSealed, &l.Domain, &l.CreatedAt, &first)
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, fmt.Errorf("devicesetup: reading a link: %w", err)
	}
	if first != nil {
		l.FirstDownloadAt = *first
	}
	return l, nil
}

// MarkDownloaded records the first download of the link under tokenHash at
// at; a later one leaves the first in place, so retries never extend it.
func (s *Store) MarkDownloaded(ctx context.Context, tokenHash []byte, at time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE device_setup_links SET first_download_at = COALESCE(first_download_at, $2)
		WHERE token_hash = $1`, tokenHash, at)
	if err != nil {
		return fmt.Errorf("devicesetup: marking a download: %w", err)
	}
	return nil
}

// Due is a link to close, without its profile.
type Due struct {
	TokenHash     []byte
	UserID        string
	AccountID     string
	AppPasswordID int64
	CreatedAt     time.Time
}

// Due lists the links made at or before before, oldest first.
func (s *Store) Due(ctx context.Context, before time.Time) ([]Due, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT token_hash, user_id, account_id, app_password_id, created_at
		FROM device_setup_links WHERE created_at <= $1 ORDER BY created_at`, before)
	if err != nil {
		return nil, fmt.Errorf("devicesetup: listing links to close: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Due, error) {
		var d Due
		err := row.Scan(&d.TokenHash, &d.UserID, &d.AccountID, &d.AppPasswordID, &d.CreatedAt)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("devicesetup: listing links to close: %w", err)
	}
	return out, nil
}

// Delete removes the link under tokenHash; one already gone is no error.
func (s *Store) Delete(ctx context.Context, tokenHash []byte) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM device_setup_links WHERE token_hash = $1`, tokenHash); err != nil {
		return fmt.Errorf("devicesetup: deleting a link: %w", err)
	}
	return nil
}
