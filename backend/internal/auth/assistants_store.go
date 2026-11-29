package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

var _ AssistantStore = (*PostgresStore)(nil)

// isRowID reports whether s has the form of a row ID. An ID from a request
// that doesn't is no row at all; asking Postgres would be an error instead.
func isRowID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F') {
				return false
			}
		}
	}
	return true
}

func allRowIDs(ids []string) bool {
	for _, id := range ids {
		if !isRowID(id) {
			return false
		}
	}
	return true
}

// rollback ends tx if it wasn't committed, adding a failure to *err.
func rollback(ctx context.Context, tx pgx.Tx, what string, err *error) {
	if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
		*err = errors.Join(*err, fmt.Errorf("auth: postgres: %s: rollback: %w", what, rbErr))
	}
}

const assistantConnectionColumns = `c.id, c.user_id, c.name, c.permission, c.origin, COALESCE(c.client_id, ''),
	c.created_at, c.last_used_at, c.revoked_at,
	ARRAY(SELECT g.account_id::text FROM assistant_connection_accounts g WHERE g.connection_id = c.id)`

func scanAssistantConnection(row pgx.Row) (AssistantConnection, error) {
	var c AssistantConnection
	if err := row.Scan(&c.ID, &c.UserID, &c.Name, &c.Permission, &c.Origin, &c.ClientID,
		&c.CreatedAt, &c.LastUsedAt, &c.RevokedAt, &c.AccountIDs); err != nil {
		return AssistantConnection{}, err
	}
	// Sorted here, not in SQL, so the order is the same whatever the
	// database's collation.
	slices.Sort(c.AccountIDs)
	return c, nil
}

// grantAssistantAccounts writes the grants of connection id, refusing any
// account that isn't userID's.
func grantAssistantAccounts(ctx context.Context, tx pgx.Tx, userID, id string, accountIDs []string) error {
	if !allRowIDs(accountIDs) {
		return ErrInvalidAssistantAccounts
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO assistant_connection_accounts (connection_id, account_id)
		 SELECT $1, m.id FROM mail_accounts m WHERE m.owner_user_id = $2 AND m.id = ANY($3::uuid[])`,
		id, userID, accountIDs)
	if err != nil {
		return err
	}
	if int(tag.RowsAffected()) != len(accountIDs) {
		return ErrInvalidAssistantAccounts
	}
	return nil
}

func (s *PostgresStore) CreateAssistantConnection(ctx context.Context, c AssistantConnection, secretHash []byte) (_ AssistantConnection, err error) {
	if !isRowID(c.UserID) {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: %w", ErrUserNotFound)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: begin: %w", err)
	}
	defer rollback(ctx, tx, "create assistant", &err)

	var id string
	if err := tx.QueryRow(ctx,
		`INSERT INTO assistant_connections (user_id, name, permission, secret_hash, origin, client_id)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		c.UserID, c.Name, c.Permission, secretHash, c.Origin, nullable(c.ClientID)).Scan(&id); err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: %w", err)
	}
	if err := grantAssistantAccounts(ctx, tx, c.UserID, id, c.AccountIDs); err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: grants: %w", err)
	}
	created, err := scanAssistantConnection(tx.QueryRow(ctx,
		`SELECT `+assistantConnectionColumns+` FROM assistant_connections c WHERE c.id = $1`, id))
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: read back: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: create assistant: commit: %w", err)
	}
	return created, nil
}

func (s *PostgresStore) ListAssistantConnections(ctx context.Context, userID string) ([]AssistantConnection, error) {
	if !isRowID(userID) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+assistantConnectionColumns+` FROM assistant_connections c WHERE c.user_id = $1 ORDER BY c.created_at, c.id`,
		userID)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistants: %w", err)
	}
	defer rows.Close()
	var out []AssistantConnection
	for rows.Next() {
		c, err := scanAssistantConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: postgres: list assistants: scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistants: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) GetAssistantConnection(ctx context.Context, userID, id string) (AssistantConnection, error) {
	return getAssistantConnection(ctx, s.pool, userID, id, "")
}

// querier is what a pool and a transaction share.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// getAssistantConnection reads userID's connection id; lock is "" or a
// locking clause such as FOR UPDATE.
func getAssistantConnection(ctx context.Context, q querier, userID, id, lock string) (AssistantConnection, error) {
	if !isRowID(userID) || !isRowID(id) {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	c, err := scanAssistantConnection(q.QueryRow(ctx,
		`SELECT `+assistantConnectionColumns+` FROM assistant_connections c WHERE c.user_id = $1 AND c.id = $2 `+lock,
		userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: get assistant: %w", err)
	}
	return c, nil
}

func (s *PostgresStore) FindAssistantBySecretHash(ctx context.Context, secretHash []byte) (AssistantConnection, error) {
	c, err := scanAssistantConnection(s.pool.QueryRow(ctx,
		`SELECT `+assistantConnectionColumns+` FROM assistant_connections c WHERE c.secret_hash = $1`, secretHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: find assistant: %w", err)
	}
	if c.Revoked() {
		return AssistantConnection{}, ErrAssistantRevoked
	}
	return c, nil
}

func (s *PostgresStore) UpdateAssistantConnection(ctx context.Context, userID, id string, change AssistantChange) (_ AssistantConnection, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: update assistant: begin: %w", err)
	}
	defer rollback(ctx, tx, "update assistant", &err)

	// Locked, so a revoke can't land between the check and the write.
	current, err := getAssistantConnection(ctx, tx, userID, id, "FOR UPDATE OF c")
	if err != nil {
		return AssistantConnection{}, err
	}
	next, err := applyAssistantChange(current, change)
	if err != nil {
		return AssistantConnection{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE assistant_connections SET name = $3, permission = $4 WHERE user_id = $1 AND id = $2`,
		userID, id, next.Name, next.Permission); err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: update assistant: %w", err)
	}
	if !slices.Equal(next.AccountIDs, current.AccountIDs) {
		if _, err := tx.Exec(ctx, `DELETE FROM assistant_connection_accounts WHERE connection_id = $1`, id); err != nil {
			return AssistantConnection{}, fmt.Errorf("auth: postgres: update assistant: grants: %w", err)
		}
		if err := grantAssistantAccounts(ctx, tx, userID, id, next.AccountIDs); err != nil {
			return AssistantConnection{}, fmt.Errorf("auth: postgres: update assistant: grants: %w", err)
		}
	}
	updated, err := getAssistantConnection(ctx, tx, userID, id, "")
	if err != nil {
		return AssistantConnection{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: update assistant: commit: %w", err)
	}
	return updated, nil
}

func (s *PostgresStore) RevokeAssistantConnection(ctx context.Context, userID, id string, at time.Time) (AssistantConnection, error) {
	if !isRowID(userID) || !isRowID(id) {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE assistant_connections SET revoked_at = COALESCE(revoked_at, $3) WHERE user_id = $1 AND id = $2`,
		userID, id, at)
	if err != nil {
		return AssistantConnection{}, fmt.Errorf("auth: postgres: revoke assistant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return AssistantConnection{}, ErrAssistantNotFound
	}
	return s.GetAssistantConnection(ctx, userID, id)
}

func (s *PostgresStore) RevokeAllAssistantConnections(ctx context.Context, userID string, at time.Time) error {
	if !isRowID(userID) {
		return nil
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE assistant_connections SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL`,
		userID, at); err != nil {
		return fmt.Errorf("auth: postgres: revoke all assistants: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteAssistantConnection(ctx context.Context, userID, id string) error {
	if !isRowID(userID) || !isRowID(id) {
		return ErrAssistantNotFound
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM assistant_connections WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return fmt.Errorf("auth: postgres: delete assistant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAssistantNotFound
	}
	return nil
}

func (s *PostgresStore) TouchAssistantConnection(ctx context.Context, userID, id string, at time.Time) error {
	if !isRowID(userID) || !isRowID(id) {
		return ErrAssistantNotFound
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE assistant_connections SET last_used_at = $3
		 WHERE user_id = $1 AND id = $2
		   AND (last_used_at IS NULL OR last_used_at <= $3::timestamptz - make_interval(secs => $4))`,
		userID, id, at, assistantTouchInterval.Seconds()); err != nil {
		return fmt.Errorf("auth: postgres: touch assistant: %w", err)
	}
	return nil
}

// optionalUID is a UID for a nullable column.
func optionalUID(uid *uint32) *int64 {
	if uid == nil {
		return nil
	}
	v := int64(*uid)
	return &v
}

func (s *PostgresStore) AppendAssistantActivity(ctx context.Context, e AssistantActivity) error {
	if !isRowID(e.ConnectionID) {
		return ErrAssistantNotFound
	}
	// The account comes from the assistant's call, which may name anything;
	// one that can't be an account is recorded as none.
	account := e.AccountID
	if !isRowID(account) {
		account = ""
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO assistant_activity (connection_id, at, tool, account_id, folder, count, draft_uid, outcome, reason)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		e.ConnectionID, e.At, e.Tool, nullable(account), nullable(e.Folder), e.Count, optionalUID(e.DraftUID),
		e.Outcome, nullable(e.Reason)); err != nil {
		return fmt.Errorf("auth: postgres: append assistant activity: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListAssistantActivity(ctx context.Context, userID, id string, before int64, limit int) ([]AssistantActivity, error) {
	if !isRowID(userID) || !isRowID(id) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT e.id, e.connection_id, e.at, e.tool, COALESCE(e.account_id::text, ''), COALESCE(e.folder, ''),
		        e.count, e.draft_uid, e.outcome, COALESCE(e.reason, '')
		 FROM assistant_activity e JOIN assistant_connections c ON c.id = e.connection_id
		 WHERE c.user_id = $1 AND e.connection_id = $2 AND ($3 = 0 OR e.id < $3)
		 ORDER BY e.id DESC LIMIT $4`,
		userID, id, before, limit)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistant activity: %w", err)
	}
	defer rows.Close()
	var out []AssistantActivity
	for rows.Next() {
		var e AssistantActivity
		var draftUID *int64
		if err := rows.Scan(&e.ID, &e.ConnectionID, &e.At, &e.Tool, &e.AccountID, &e.Folder,
			&e.Count, &draftUID, &e.Outcome, &e.Reason); err != nil {
			return nil, fmt.Errorf("auth: postgres: list assistant activity: scan: %w", err)
		}
		if draftUID != nil {
			uid := uint32(*draftUID)
			e.DraftUID = &uid
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistant activity: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) PruneAssistantActivity(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM assistant_activity WHERE at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("auth: postgres: prune assistant activity: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *PostgresStore) InsertAssistantDraft(ctx context.Context, userID string, d AssistantDraft) error {
	if !isRowID(userID) || !isRowID(d.ConnectionID) || !isRowID(d.AccountID) {
		return ErrAssistantNotFound
	}
	// Both the connection and the account must be userID's. A row already at
	// that UID can only be this same draft written again, so it is replaced.
	tag, err := s.pool.Exec(ctx,
		`INSERT INTO assistant_drafts (connection_id, account_id, folder, uid_validity, uid, message_id)
		 SELECT c.id, m.id, $4, $5, $6, $7
		 FROM assistant_connections c JOIN mail_accounts m ON m.owner_user_id = c.user_id
		 WHERE c.user_id = $1 AND c.id = $2 AND m.id = $3
		 ON CONFLICT (account_id, folder, uid_validity, uid)
		 DO UPDATE SET connection_id = EXCLUDED.connection_id, message_id = EXCLUDED.message_id, updated_at = now()`,
		userID, d.ConnectionID, d.AccountID, d.Folder, int64(d.UIDValidity), int64(d.UID), d.MessageID)
	if err != nil {
		return fmt.Errorf("auth: postgres: insert assistant draft: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAssistantNotFound
	}
	return nil
}

const assistantDraftColumns = `d.connection_id, c.name, d.account_id, d.folder, d.uid_validity, d.uid, d.message_id, d.created_at, d.updated_at`

func scanAssistantDraft(row pgx.Row) (AssistantDraft, error) {
	var d AssistantDraft
	var uidValidity, uid int64
	if err := row.Scan(&d.ConnectionID, &d.ConnectionName, &d.AccountID, &d.Folder, &uidValidity, &uid,
		&d.MessageID, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return AssistantDraft{}, err
	}
	d.UIDValidity, d.UID = uint32(uidValidity), uint32(uid)
	return d, nil
}

func (s *PostgresStore) FindAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) (AssistantDraft, error) {
	if !isRowID(userID) || !isRowID(accountID) {
		return AssistantDraft{}, ErrAssistantDraftNotFound
	}
	d, err := scanAssistantDraft(s.pool.QueryRow(ctx,
		`SELECT `+assistantDraftColumns+`
		 FROM assistant_drafts d JOIN assistant_connections c ON c.id = d.connection_id
		 WHERE c.user_id = $1 AND d.account_id = $2 AND d.folder = $3 AND d.uid_validity = $4 AND d.uid = $5`,
		userID, accountID, folder, int64(uidValidity), int64(uid)))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssistantDraft{}, ErrAssistantDraftNotFound
	}
	if err != nil {
		return AssistantDraft{}, fmt.Errorf("auth: postgres: find assistant draft: %w", err)
	}
	return d, nil
}

func (s *PostgresStore) MoveAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, oldUID, newUID uint32, messageID string) error {
	if !isRowID(userID) || !isRowID(accountID) {
		return ErrAssistantDraftNotFound
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE assistant_drafts d SET uid = $6, message_id = $7, updated_at = now()
		 FROM assistant_connections c
		 WHERE c.id = d.connection_id AND c.user_id = $1
		   AND d.account_id = $2 AND d.folder = $3 AND d.uid_validity = $4 AND d.uid = $5`,
		userID, accountID, folder, int64(uidValidity), int64(oldUID), int64(newUID), messageID)
	if err != nil {
		return fmt.Errorf("auth: postgres: move assistant draft: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAssistantDraftNotFound
	}
	return nil
}

func (s *PostgresStore) DeleteAssistantDraft(ctx context.Context, userID, accountID, folder string, uidValidity, uid uint32) error {
	if !isRowID(userID) || !isRowID(accountID) {
		return nil
	}
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM assistant_drafts d USING assistant_connections c
		 WHERE c.id = d.connection_id AND c.user_id = $1
		   AND d.account_id = $2 AND d.folder = $3 AND d.uid_validity = $4 AND d.uid = $5`,
		userID, accountID, folder, int64(uidValidity), int64(uid)); err != nil {
		return fmt.Errorf("auth: postgres: delete assistant draft: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListAssistantDrafts(ctx context.Context, userID, accountID string) ([]AssistantDraft, error) {
	if !isRowID(userID) || !isRowID(accountID) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+assistantDraftColumns+`
		 FROM assistant_drafts d JOIN assistant_connections c ON c.id = d.connection_id
		 WHERE c.user_id = $1 AND d.account_id = $2
		 ORDER BY d.folder, d.uid_validity, d.uid`,
		userID, accountID)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistant drafts: %w", err)
	}
	defer rows.Close()
	var out []AssistantDraft
	for rows.Next() {
		d, err := scanAssistantDraft(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: postgres: list assistant drafts: scan: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list assistant drafts: %w", err)
	}
	return out, nil
}
