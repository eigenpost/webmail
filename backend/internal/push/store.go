package push

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PrivateKeyColumn is where the sealed VAPID private key lives. The table
// holds one row, id 1.
var PrivateKeyColumn = secrets.Column{Table: "push_keys", Name: "private_key_encrypted", IDColumn: "id"}

// keysRowID is the one row of push_keys.
const keysRowID = "1"

// Store keeps push's own state in Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore is the push state in pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// GetOrCreateKeys returns the install's key pair, creating it with generate
// the first time. Several servers may start at once on an empty table: each
// inserts only if no row exists and then reads the row back, so all of them
// end up with the same pair, and the losers' fresh pairs are thrown away.
func (s *Store) GetOrCreateKeys(ctx context.Context, keys *secrets.Keyring, generate func() (pub, priv []byte, err error)) (pub, priv []byte, err error) {
	pub, priv, found, err := s.loadKeys(ctx, keys)
	if err != nil || found {
		return pub, priv, err
	}
	newPub, newPriv, err := generate()
	if err != nil {
		return nil, nil, fmt.Errorf("push: generate keys: %w", err)
	}
	sealed, err := keys.Seal(newPriv, PrivateKeyColumn.AD(keysRowID))
	if err != nil {
		return nil, nil, fmt.Errorf("push: encrypt private key: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO push_keys (id, public_key, private_key_encrypted) VALUES (1, $1, $2)
		ON CONFLICT (id) DO NOTHING`, newPub, sealed); err != nil {
		return nil, nil, fmt.Errorf("push: store keys: %w", err)
	}
	pub, priv, found, err = s.loadKeys(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, errors.New("push: keys missing after storing them")
	}
	return pub, priv, nil
}

func (s *Store) loadKeys(ctx context.Context, keys *secrets.Keyring) (pub, priv []byte, found bool, err error) {
	var sealed []byte
	err = s.pool.QueryRow(ctx, `SELECT public_key, private_key_encrypted FROM push_keys WHERE id = 1`).Scan(&pub, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("push: load keys: %w", err)
	}
	priv, err = keys.Open(sealed, PrivateKeyColumn.AD(keysRowID))
	if err != nil {
		return nil, nil, false, fmt.Errorf("push: decrypt private key: %w", err)
	}
	return pub, priv, true, nil
}

// Upsert saves a browser subscription. A known endpoint gets the new keys and
// moves to this session and user: the browser subscribed again, perhaps after
// someone else signed in on it.
func (s *Store) Upsert(ctx context.Context, userID, sessionID, endpoint string, p256dh, authSecret []byte, origin string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO push_devices (user_id, session_id, endpoint, p256dh, auth, origin)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (endpoint) DO UPDATE
		SET user_id = EXCLUDED.user_id, session_id = EXCLUDED.session_id,
		    p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, origin = EXCLUDED.origin`,
		userID, sessionID, endpoint, p256dh, authSecret, origin)
	if err != nil {
		return fmt.Errorf("push: save device: %w", err)
	}
	return nil
}

// DeleteForUser removes userID's subscription at endpoint, if there is one,
// and returns how many devices the user still has, so the caller knows
// whether to stop watching their mail.
func (s *Store) DeleteForUser(ctx context.Context, userID, endpoint string) (remaining int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("push: delete device: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err == nil {
			err = fmt.Errorf("push: delete device: rollback: %w", rbErr)
		}
	}()
	if _, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE user_id = $1 AND endpoint = $2`, userID, endpoint); err != nil {
		return 0, fmt.Errorf("push: delete device: %w", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM push_devices WHERE user_id = $1`, userID).Scan(&remaining); err != nil {
		return 0, fmt.Errorf("push: count devices: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("push: delete device: %w", err)
	}
	return remaining, nil
}

// ListForUser returns userID's devices, oldest first.
func (s *Store) ListForUser(ctx context.Context, userID string) ([]Device, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, session_id, endpoint, p256dh, auth, origin
		FROM push_devices WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("push: list devices: %w", err)
	}
	defer rows.Close()
	var devices []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.UserID, &d.SessionID, &d.Endpoint, &d.P256dh, &d.Auth, &d.Origin); err != nil {
			return nil, fmt.Errorf("push: list devices: scan: %w", err)
		}
		devices = append(devices, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("push: list devices: %w", err)
	}
	return devices, nil
}

// UsersWithDevices returns every user with at least one device: the people
// whose mail is watched from the start.
func (s *Store) UsersWithDevices(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT user_id FROM push_devices ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("push: list users: %w", err)
	}
	defer rows.Close()
	var users []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("push: list users: scan: %w", err)
		}
		users = append(users, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("push: list users: %w", err)
	}
	return users, nil
}

// DeleteEndpoint removes a subscription whoever owns it, for when its push
// service says it no longer exists.
func (s *Store) DeleteEndpoint(ctx context.Context, endpoint string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM push_devices WHERE endpoint = $1`, endpoint); err != nil {
		return fmt.Errorf("push: delete endpoint: %w", err)
	}
	return nil
}

// MarkSuccess records that the push service accepted a push for the device.
func (s *Store) MarkSuccess(ctx context.Context, deviceID string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE push_devices SET last_success_at = now() WHERE id = $1`, deviceID); err != nil {
		return fmt.Errorf("push: mark success: %w", err)
	}
	return nil
}

// FolderState is where watching a folder left off.
type FolderState struct {
	UIDValidity uint32
	UIDNext     uint32
}

// SaveFolderState records where watching an account's folder left off.
func (s *Store) SaveFolderState(ctx context.Context, userID, accountID, folder string, uidValidity, uidNext uint32) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO push_folder_state (user_id, account_id, folder, uid_validity, uid_next, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (account_id, folder) DO UPDATE
		SET user_id = EXCLUDED.user_id, uid_validity = EXCLUDED.uid_validity,
		    uid_next = EXCLUDED.uid_next, updated_at = now()`,
		userID, accountID, folder, int64(uidValidity), int64(uidNext))
	if err != nil {
		return fmt.Errorf("push: save folder state: %w", err)
	}
	return nil
}

// LoadFolderState returns where watching userID's folders left off, by
// account and then folder. Only positions saved in the last day count: mail
// older than that is no news, and resuming from it would announce it late.
// The manager rewrites a quiet folder's position hourly, so it stays recent.
func (s *Store) LoadFolderState(ctx context.Context, userID string) (map[string]map[string]FolderState, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT account_id, folder, uid_validity, uid_next FROM push_folder_state
		WHERE user_id = $1 AND updated_at > now() - interval '24 hours'`, userID)
	if err != nil {
		return nil, fmt.Errorf("push: load folder state: %w", err)
	}
	defer rows.Close()
	states := map[string]map[string]FolderState{}
	for rows.Next() {
		var (
			accountID, folder    string
			uidValidity, uidNext int64
		)
		if err := rows.Scan(&accountID, &folder, &uidValidity, &uidNext); err != nil {
			return nil, fmt.Errorf("push: load folder state: scan: %w", err)
		}
		if states[accountID] == nil {
			states[accountID] = map[string]FolderState{}
		}
		states[accountID][folder] = FolderState{UIDValidity: uint32(uidValidity), UIDNext: uint32(uidNext)}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("push: load folder state: %w", err)
	}
	return states, nil
}

// RecordReauth notes that an account's refused password was announced. It
// reports false when it already was, so the announcement goes out once.
func (s *Store) RecordReauth(ctx context.Context, accountID string) (recorded bool, err error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO push_reauth_notices (account_id) VALUES ($1) ON CONFLICT (account_id) DO NOTHING`, accountID)
	if err != nil {
		return false, fmt.Errorf("push: record reauth: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReauthRecorded reports whether an account's refused password was already
// announced.
func (s *Store) ReauthRecorded(ctx context.Context, accountID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM push_reauth_notices WHERE account_id = $1)`, accountID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("push: check reauth: %w", err)
	}
	return exists, nil
}

// ClearReauth forgets the announcement once the account works again, so a
// later refusal is announced afresh.
func (s *Store) ClearReauth(ctx context.Context, accountID string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM push_reauth_notices WHERE account_id = $1`, accountID); err != nil {
		return fmt.Errorf("push: clear reauth: %w", err)
	}
	return nil
}
