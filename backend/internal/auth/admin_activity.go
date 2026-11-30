package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AdminActivity is one change an administrator made in the admin app: who,
// what, to what and when. Target is an address, domain, provider, queue id
// or person's address; never a password, secret or message content.
type AdminActivity struct {
	ID          int64
	At          time.Time
	UserID      string
	UserAddress string
	Action      string
	Target      string
}

// AdminActivityKeep is how long the activity log keeps an entry.
const AdminActivityKeep = 90 * 24 * time.Hour

// AdminActivityLog keeps the admin app's activity log in PostgreSQL.
type AdminActivityLog struct {
	pool *pgxpool.Pool
}

// NewAdminActivityLog keeps the activity log in the database pool reaches.
func NewAdminActivityLog(pool *pgxpool.Pool) *AdminActivityLog {
	return &AdminActivityLog{pool: pool}
}

// ErrBadActivity means an entry was refused before it reached the database.
var ErrBadActivity = errors.New("auth: activity entry needs a user and an action")

// RecordAdminActivity adds an entry for userID.
func (l *AdminActivityLog) RecordAdminActivity(ctx context.Context, userID, action, target string) error {
	if !isRowID(userID) || action == "" {
		return ErrBadActivity
	}
	if _, err := l.pool.Exec(ctx,
		`INSERT INTO admin_activity (user_id, action, target) VALUES ($1, $2, $3)`, userID, action, target,
	); err != nil {
		return fmt.Errorf("auth: postgres: record admin activity: %w", err)
	}
	return nil
}

// ActivityFilter narrows the activity log; empty fields match every entry.
type ActivityFilter struct {
	// UserID is the person who made the change.
	UserID string
	// Domain, lower case, matches entries whose target is the domain or an
	// address at it.
	Domain string
}

// ListAdminActivity returns up to limit entries newest first: those before
// the entry before (0 for the newest) that filter matches. The filter is
// applied in the query, so a page is always full while entries remain.
func (l *AdminActivityLog) ListAdminActivity(ctx context.Context, filter ActivityFilter, before int64, limit int) ([]AdminActivity, error) {
	if filter.UserID != "" && !isRowID(filter.UserID) {
		return []AdminActivity{}, nil
	}
	var who *string
	if filter.UserID != "" {
		who = &filter.UserID
	}
	var until *int64
	if before > 0 {
		until = &before
	}
	rows, err := l.pool.Query(ctx, `
		SELECT a.id, a.at, a.user_id, COALESCE(u.sign_in_address, p.imap_username, ''), a.action, a.target
		FROM admin_activity a
		JOIN users u ON u.id = a.user_id
		LEFT JOIN mail_accounts p ON p.id = u.primary_account_id
		WHERE ($1::uuid IS NULL OR a.user_id = $1) AND ($2::bigint IS NULL OR a.id < $2)
			AND ($4::text = '' OR lower(a.target) = $4::text OR right(lower(a.target), length($4::text) + 1) = '@' || $4::text)
		ORDER BY a.id DESC
		LIMIT $3`, who, until, limit, filter.Domain)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list admin activity: %w", err)
	}
	defer rows.Close()
	out := []AdminActivity{}
	for rows.Next() {
		var a AdminActivity
		if err := rows.Scan(&a.ID, &a.At, &a.UserID, &a.UserAddress, &a.Action, &a.Target); err != nil {
			return nil, fmt.Errorf("auth: postgres: list admin activity: scan: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list admin activity: %w", err)
	}
	return out, nil
}

// PruneActivity deletes the entries older than keep and returns how many.
func (l *AdminActivityLog) PruneActivity(ctx context.Context, keep time.Duration) (int64, error) {
	tag, err := l.pool.Exec(ctx, `DELETE FROM admin_activity WHERE at < $1`, time.Now().Add(-keep))
	if err != nil {
		return 0, fmt.Errorf("auth: postgres: prune admin activity: %w", err)
	}
	return tag.RowsAffected(), nil
}
