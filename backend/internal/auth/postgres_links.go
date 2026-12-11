package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) GetRecoveryAddress(ctx context.Context, userID string) (string, bool, error) {
	var address string
	err := s.pool.QueryRow(ctx, `SELECT address FROM recovery_addresses WHERE user_id = $1`, userID).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("auth: postgres: get recovery address: %w", err)
	}
	return address, true, nil
}

func (s *PostgresStore) SetRecoveryAddress(ctx context.Context, userID, address string) error {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO recovery_addresses (user_id, address) VALUES ($1, $2)
		 ON CONFLICT (user_id) DO UPDATE SET address = EXCLUDED.address, confirmed_at = now()`,
		userID, address); err != nil {
		return fmt.Errorf("auth: postgres: set recovery address: %w", err)
	}
	return nil
}

func scanAccountLink(row pgx.Row) (AccountLink, error) {
	var l AccountLink
	err := row.Scan(&l.ID, &l.Kind, &l.UserID, &l.Address, &l.RecoveryAddress, &l.CreatedBy, &l.ExpiresAt, &l.UsedAt, &l.CreatedAt)
	return l, err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *PostgresStore) CreateAccountLink(ctx context.Context, token string, link AccountLink) (AccountLink, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: create account link: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM account_links WHERE COALESCE(used_at, expires_at) < now() - make_interval(secs => $1)`,
		linkRetention.Seconds()); err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: create account link: clean up: %w", err)
	}
	if link.UserID != "" {
		_, err = tx.Exec(ctx, `DELETE FROM account_links WHERE kind = $1 AND user_id = $2 AND used_at IS NULL`, link.Kind, link.UserID)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM account_links WHERE kind = $1 AND user_id IS NULL AND address = $2 AND used_at IS NULL`, link.Kind, link.Address)
	}
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: create account link: replace older: %w", err)
	}
	created, err := scanAccountLink(tx.QueryRow(ctx,
		`INSERT INTO account_links (token_hash, kind, user_id, address, recovery_address, created_by, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+accountLinkColumns,
		HashSessionToken(token), link.Kind, nullable(link.UserID), nullable(link.Address), nullable(link.RecoveryAddress),
		nullable(link.CreatedBy), link.ExpiresAt))
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: create account link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: create account link: commit: %w", err)
	}
	return created, nil
}

func (s *PostgresStore) FindAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error) {
	return s.accountLink(ctx, `SELECT `+accountLinkColumns+` FROM account_links
		 WHERE token_hash = $1 AND kind = $2 AND used_at IS NULL AND expires_at > $3`, token, kind, now)
}

func (s *PostgresStore) UseAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error) {
	return s.accountLink(ctx, `UPDATE account_links SET used_at = $3
		 WHERE token_hash = $1 AND kind = $2 AND used_at IS NULL AND expires_at > $3
		 RETURNING `+accountLinkColumns, token, kind, now)
}

func (s *PostgresStore) accountLink(ctx context.Context, query, token string, kind LinkKind, now time.Time) (AccountLink, error) {
	l, err := scanAccountLink(s.pool.QueryRow(ctx, query, HashSessionToken(token), kind, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountLink{}, ErrLinkInvalid
	}
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: account link: %w", err)
	}
	return l, nil
}

func (s *PostgresStore) ListAccountLinks(ctx context.Context, kind LinkKind) ([]AccountLink, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+accountLinkColumns+` FROM account_links WHERE kind = $1 ORDER BY created_at DESC`, kind)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list account links: %w", err)
	}
	defer rows.Close()
	var out []AccountLink
	for rows.Next() {
		l, err := scanAccountLink(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: postgres: list account links: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list account links: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) GetAccountLink(ctx context.Context, id string, kind LinkKind) (AccountLink, error) {
	l, err := scanAccountLink(s.pool.QueryRow(ctx, `SELECT `+accountLinkColumns+` FROM account_links WHERE id::text = $1 AND kind = $2`, id, kind))
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountLink{}, ErrLinkInvalid
	}
	if err != nil {
		return AccountLink{}, fmt.Errorf("auth: postgres: get account link: %w", err)
	}
	return l, nil
}

func (s *PostgresStore) DeleteAccountLink(ctx context.Context, id string, kind LinkKind) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM account_links WHERE id::text = $1 AND kind = $2`, id, kind)
	if err != nil {
		return fmt.Errorf("auth: postgres: delete account link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLinkInvalid
	}
	return nil
}

func (s *PostgresStore) UsersHoldingMailbox(ctx context.Context, imapHost, username string) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT DISTINCT owner_user_id::text FROM mail_accounts
		 WHERE lower(rtrim(imap_host, '.')) = lower(rtrim($1, '.')) AND lower(imap_username) = lower($2)`,
		imapHost, username)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: users holding mailbox: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("auth: postgres: users holding mailbox: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: users holding mailbox: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) PendingRecoveryAddress(ctx context.Context, userID string, now time.Time) (string, bool, error) {
	var address string
	err := s.pool.QueryRow(ctx,
		`SELECT address FROM account_links
		 WHERE kind = 'confirm_recovery' AND user_id = $1 AND used_at IS NULL AND expires_at > $2
		 ORDER BY created_at DESC LIMIT 1`, userID, now).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("auth: postgres: pending recovery address: %w", err)
	}
	return address, true, nil
}

func (s *PostgresStore) CancelPendingRecoveryAddress(ctx context.Context, userID string) error {
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM account_links WHERE kind = 'confirm_recovery' AND user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return fmt.Errorf("auth: postgres: cancel pending recovery address: %w", err)
	}
	return nil
}

func (s *PostgresStore) InsertRecoveryActionRecord(ctx context.Context, record RecoveryActionRecord) (RecoveryActionRecord, error) {
	row := s.pool.QueryRow(ctx,
		`INSERT INTO recovery_action_records (administrator_user_id, affected_user_id, action)
		 VALUES ($1, $2, $3)
		 RETURNING id, administrator_user_id, affected_user_id, action, created_at`,
		record.AdministratorUserID, record.AffectedUserID, record.Action,
	)
	var r RecoveryActionRecord
	if err := row.Scan(&r.ID, &r.AdministratorUserID, &r.AffectedUserID, &r.Action, &r.CreatedAt); err != nil {
		return RecoveryActionRecord{}, fmt.Errorf("auth: postgres: insert recovery action record: %w", err)
	}
	return r, nil
}

func (s *PostgresStore) ListRecoveryActionRecords(ctx context.Context) ([]RecoveryActionRecord, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, administrator_user_id, affected_user_id, action, created_at
		 FROM recovery_action_records ORDER BY created_at`,
	)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list recovery action records: %w", err)
	}
	defer rows.Close()

	var records []RecoveryActionRecord
	for rows.Next() {
		var r RecoveryActionRecord
		if err := rows.Scan(&r.ID, &r.AdministratorUserID, &r.AffectedUserID, &r.Action, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth: postgres: list recovery action records: scan: %w", err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list recovery action records: %w", err)
	}
	return records, nil
}

func (s *PostgresStore) CountAdministrators(ctx context.Context) (int, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE is_administrator`).Scan(&n); err != nil {
		return 0, fmt.Errorf("auth: postgres: count administrators: %w", err)
	}
	return n, nil
}

func (s *PostgresStore) ListUsers(ctx context.Context) ([]UserSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, COALESCE(u.sign_in_address, p.imap_username, ''), u.is_administrator,
		       EXISTS (SELECT 1 FROM two_factor_credentials t WHERE t.user_id = u.id AND t.totp_secret_encrypted IS NOT NULL),
		       u.created_at
		FROM `+usersWithPrimary)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list users: %w", err)
	}
	defer rows.Close()
	var out []UserSummary
	for rows.Next() {
		var u UserSummary
		if err := rows.Scan(&u.ID, &u.Address, &u.IsAdministrator, &u.TwoFactor, &u.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth: postgres: list users: scan: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list users: %w", err)
	}
	return out, nil
}

// setAdministratorSQL changes the role in one statement. It first locks every
// administrator's row, always in id order so two of these never deadlock, and
// counts the others among them; count reads them all, so all are locked. A
// concurrent removal waits for the lock and, once it has it, sees the other's
// change and is refused if it would leave none.
const setAdministratorSQL = `
	WITH admins AS MATERIALIZED (
		SELECT id FROM users WHERE is_administrator ORDER BY id FOR UPDATE
	)
	UPDATE users SET is_administrator = $2
	WHERE id = $1 AND ($2 OR (SELECT count(*) FROM admins WHERE admins.id <> $1) > 0)
	RETURNING id`

func (s *PostgresStore) SetAdministrator(ctx context.Context, userID string, administrator bool) error {
	if !isRowID(userID) {
		return fmt.Errorf("auth: postgres: set administrator: %w", ErrUserNotFound)
	}
	var id string
	err := s.pool.QueryRow(ctx, setAdministratorSQL, userID, administrator).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("auth: postgres: set administrator: %w", err)
	}
	// Nothing changed: either there is no such user or it was the last
	// administrator. Which one is only told apart here, after the fact.
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		return fmt.Errorf("auth: postgres: set administrator: %w", err)
	}
	if !exists {
		return fmt.Errorf("auth: postgres: set administrator: %w", ErrUserNotFound)
	}
	return ErrLastAdministrator
}

func (s *PostgresStore) PromoteAdministratorByAddress(ctx context.Context, address string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET is_administrator = true WHERE sign_in_address = $1`, address)
	if err != nil {
		return false, fmt.Errorf("auth: postgres: promote administrator: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
