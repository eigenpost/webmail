// Package schedule sends messages at a time the person chose. The message
// waits in the account's Scheduled folder on the mail server; Postgres keeps
// only which message to send, when, and how far it got.
package schedule

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// State is where a scheduled message is on its way out.
type State string

const (
	StateWaiting State = "waiting"
	StateSending State = "sending"
	StateFailed  State = "failed"
	StateSent    State = "sent"
)

// Failure is why a failed message didn't go out.
type Failure string

const (
	// FailureRejected: the mail server refused the message or a recipient.
	FailureRejected Failure = "rejected"
	// FailureAuth: the stored password was refused.
	FailureAuth Failure = "auth"
	// FailureUnreachable: the server stayed unreachable for too long.
	FailureUnreachable Failure = "unreachable"
	// FailureUncertain: Eigenpost stopped mid-send, so the message may have
	// gone out. It is never retried by itself.
	FailureUncertain Failure = "uncertain"
)

var (
	// ErrNotFound is no schedule for that message.
	ErrNotFound = errors.New("schedule: not found")
	// ErrBusy is a schedule that is being sent right now, so it can't be
	// sent again or cancelled.
	ErrBusy = errors.New("schedule: being sent")
)

// Origin is the message a scheduled one replies to or forwards, marked once
// the scheduled one has gone out.
type Origin struct {
	Folder      string
	UID         uint32
	UIDValidity uint32
	Kind        string
}

// Scheduled is one row of scheduled_sends.
type Scheduled struct {
	ID          string
	UserID      string
	AccountID   string
	Folder      string
	UIDValidity uint32
	UID         uint32
	SendAt      time.Time
	State       State
	// Failure is empty unless State is StateFailed.
	Failure       Failure
	Attempts      int
	NextAttemptAt time.Time
	// ClaimedAt is zero unless a scheduler holds the row.
	ClaimedAt time.Time
	Origin    *Origin
	CreatedAt time.Time
}

// Store keeps the schedules in Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore is the schedules in pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const columns = `id, user_id, account_id, folder, uid_validity, uid, send_at, state, failure,
	attempts, next_attempt_at, claimed_at, origin_folder, origin_uid, origin_uid_validity,
	origin_kind, created_at`

// scan reads one row selected with columns.
func scan(row pgx.Row) (Scheduled, error) {
	var (
		s                       Scheduled
		uidValidity, uid        int64
		failure                 *string
		claimedAt               *time.Time
		originFolder            *string
		originUID, originUIDVal *int64
		originKind              *string
	)
	err := row.Scan(&s.ID, &s.UserID, &s.AccountID, &s.Folder, &uidValidity, &uid, &s.SendAt,
		&s.State, &failure, &s.Attempts, &s.NextAttemptAt, &claimedAt, &originFolder,
		&originUID, &originUIDVal, &originKind, &s.CreatedAt)
	if err != nil {
		return Scheduled{}, err
	}
	s.UIDValidity, s.UID = uint32(uidValidity), uint32(uid)
	if failure != nil {
		s.Failure = Failure(*failure)
	}
	if claimedAt != nil {
		s.ClaimedAt = *claimedAt
	}
	if originFolder != nil && originUID != nil && originUIDVal != nil && originKind != nil {
		s.Origin = &Origin{Folder: *originFolder, UID: uint32(*originUID), UIDValidity: uint32(*originUIDVal), Kind: *originKind}
	}
	return s, nil
}

// collect reads every row selected with columns.
func collect(rows pgx.Rows) ([]Scheduled, error) {
	defer rows.Close()
	var out []Scheduled
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// bySendAt orders schedules earliest first, as the list shows them and as
// the due ones are sent.
func bySendAt(a, b Scheduled) int {
	if c := a.SendAt.Compare(b.SendAt); c != 0 {
		return c
	}
	return cmp.Compare(a.UID, b.UID)
}

// Insert saves a new schedule for a message just appended to its folder. It
// starts waiting, first due at SendAt. ID, State, Failure, Attempts,
// NextAttemptAt, ClaimedAt and CreatedAt in s are ignored; the stored row is
// returned.
func (st *Store) Insert(ctx context.Context, s Scheduled) (Scheduled, error) {
	var originFolder, originKind *string
	var originUID, originUIDVal *int64
	if o := s.Origin; o != nil {
		uid, val := int64(o.UID), int64(o.UIDValidity)
		originFolder, originUID, originUIDVal, originKind = &o.Folder, &uid, &val, &o.Kind
	}
	row := st.pool.QueryRow(ctx, `
		INSERT INTO scheduled_sends (user_id, account_id, folder, uid_validity, uid, send_at,
			state, next_attempt_at, origin_folder, origin_uid, origin_uid_validity, origin_kind)
		VALUES ($1, $2, $3, $4, $5, $6, 'waiting', $6, $7, $8, $9, $10)
		RETURNING `+columns,
		s.UserID, s.AccountID, s.Folder, int64(s.UIDValidity), int64(s.UID), s.SendAt,
		originFolder, originUID, originUIDVal, originKind)
	out, err := scan(row)
	if err != nil {
		return Scheduled{}, fmt.Errorf("schedule: insert: %w", err)
	}
	return out, nil
}

// ClaimDue takes up to limit waiting rows due by now and marks them sending,
// earliest first. Rows another scheduler has locked are skipped rather than
// waited for, and a claimed row is no longer waiting, so two servers sharing
// the database never both take the same row.
func (st *Store) ClaimDue(ctx context.Context, now time.Time, limit int) ([]Scheduled, error) {
	rows, err := st.pool.Query(ctx, `
		UPDATE scheduled_sends SET state = 'sending', claimed_at = $1
		WHERE id IN (
			SELECT id FROM scheduled_sends
			WHERE state = 'waiting' AND next_attempt_at <= $1
			ORDER BY send_at, uid
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+columns, now, limit)
	if err != nil {
		return nil, fmt.Errorf("schedule: claim due: %w", err)
	}
	claimed, err := collect(rows)
	if err != nil {
		return nil, fmt.Errorf("schedule: claim due: %w", err)
	}
	// RETURNING has no order of its own.
	slices.SortFunc(claimed, bySendAt)
	return claimed, nil
}

// ClaimOne takes the schedule of accountID's message uid for sending now,
// whether it was waiting or had failed: asking to send it is the person's
// choice, even after an uncertain failure. It returns ErrBusy when the row
// is already being sent and ErrNotFound when there is none.
func (st *Store) ClaimOne(ctx context.Context, accountID string, uid uint32, now time.Time) (Scheduled, error) {
	row := st.pool.QueryRow(ctx, `
		UPDATE scheduled_sends SET state = 'sending', failure = NULL, claimed_at = $3
		WHERE id = (
			SELECT id FROM scheduled_sends WHERE account_id = $1 AND uid = $2
			ORDER BY created_at DESC LIMIT 1
		) AND state IN ('waiting', 'failed')
		RETURNING `+columns, accountID, int64(uid), now)
	s, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scheduled{}, st.missingOrBusy(ctx, accountID, uid, "claim")
	}
	if err != nil {
		return Scheduled{}, fmt.Errorf("schedule: claim: %w", err)
	}
	return s, nil
}

// missingOrBusy tells apart why a change to accountID's message uid matched
// no row it could change.
func (st *Store) missingOrBusy(ctx context.Context, accountID string, uid uint32, op string) error {
	_, err := st.GetByUID(ctx, accountID, uid)
	switch {
	case errors.Is(err, ErrNotFound):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("schedule: %s: %w", op, err)
	default:
		return ErrBusy
	}
}

// MarkSent records that the message went out. The caller deletes the row
// once the Scheduled copy is gone; until then a sent row is not shown and
// never claimed again.
func (st *Store) MarkSent(ctx context.Context, id string) error {
	return st.update(ctx, "mark sent", `
		UPDATE scheduled_sends SET state = 'sent', failure = NULL, claimed_at = NULL
		WHERE id = $1`, id)
}

// MarkFailed ends a send in progress with failure. Only a sending row
// changes: one already recovered as uncertain keeps saying so.
func (st *Store) MarkFailed(ctx context.Context, id string, failure Failure) error {
	return st.update(ctx, "mark failed", `
		UPDATE scheduled_sends SET state = 'failed', failure = $2, claimed_at = NULL
		WHERE id = $1 AND state = 'sending'`, id, string(failure))
}

// Retry puts a send in progress back to waiting, due again at nextAttemptAt,
// after attempts tries. Only a sending row changes: putting back one that
// was recovered as uncertain could send the message twice.
func (st *Store) Retry(ctx context.Context, id string, nextAttemptAt time.Time, attempts int) error {
	return st.update(ctx, "retry", `
		UPDATE scheduled_sends SET state = 'waiting', claimed_at = NULL,
			next_attempt_at = $2, attempts = $3
		WHERE id = $1 AND state = 'sending'`, id, nextAttemptAt, attempts)
}

// Delete removes the row with id. A row already gone is not an error: the
// person may have cancelled it in the meantime.
func (st *Store) Delete(ctx context.Context, id string) error {
	if _, err := st.pool.Exec(ctx, `DELETE FROM scheduled_sends WHERE id = $1`, id); err != nil {
		return fmt.Errorf("schedule: delete: %w", err)
	}
	return nil
}

// update runs a statement that changes the row with id, and returns
// ErrNotFound when no row matched.
func (st *Store) update(ctx context.Context, op, sql string, args ...any) error {
	tag, err := st.pool.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("schedule: %s: %w", op, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RecoverStale fails every row still sending that was claimed before
// claimedBefore, as uncertain, and returns them so the person can be told.
// Such a row means a scheduler stopped mid-send: the message may have gone
// out, so it is never sent again without the person asking.
func (st *Store) RecoverStale(ctx context.Context, claimedBefore time.Time) ([]Scheduled, error) {
	rows, err := st.pool.Query(ctx, `
		UPDATE scheduled_sends SET state = 'failed', failure = 'uncertain', claimed_at = NULL
		WHERE state = 'sending' AND claimed_at < $1
		RETURNING `+columns, claimedBefore)
	if err != nil {
		return nil, fmt.Errorf("schedule: recover stale: %w", err)
	}
	recovered, err := collect(rows)
	if err != nil {
		return nil, fmt.Errorf("schedule: recover stale: %w", err)
	}
	slices.SortFunc(recovered, bySendAt)
	return recovered, nil
}

// ListByAccount returns accountID's schedules not yet sent, earliest first.
func (st *Store) ListByAccount(ctx context.Context, accountID string) ([]Scheduled, error) {
	rows, err := st.pool.Query(ctx, `
		SELECT `+columns+` FROM scheduled_sends
		WHERE account_id = $1 AND state <> 'sent'
		ORDER BY send_at, uid`, accountID)
	if err != nil {
		return nil, fmt.Errorf("schedule: list: %w", err)
	}
	list, err := collect(rows)
	if err != nil {
		return nil, fmt.Errorf("schedule: list: %w", err)
	}
	return list, nil
}

// GetByUID returns the schedule of accountID's message uid. The API names a
// scheduled message by UID alone; should the folder ever have been
// recreated under a new UIDVALIDITY, the newest row is the live one.
func (st *Store) GetByUID(ctx context.Context, accountID string, uid uint32) (Scheduled, error) {
	row := st.pool.QueryRow(ctx, `
		SELECT `+columns+` FROM scheduled_sends
		WHERE account_id = $1 AND uid = $2
		ORDER BY created_at DESC LIMIT 1`, accountID, int64(uid))
	s, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scheduled{}, ErrNotFound
	}
	if err != nil {
		return Scheduled{}, fmt.Errorf("schedule: get: %w", err)
	}
	return s, nil
}

// DeleteByUID removes the schedule of accountID's message uid and returns
// it, so the caller can move the message out of Scheduled. A row being sent
// can't be cancelled: it returns ErrBusy. ErrNotFound when there is none.
func (st *Store) DeleteByUID(ctx context.Context, accountID string, uid uint32) (Scheduled, error) {
	row := st.pool.QueryRow(ctx, `
		DELETE FROM scheduled_sends
		WHERE id = (
			SELECT id FROM scheduled_sends WHERE account_id = $1 AND uid = $2
			ORDER BY created_at DESC LIMIT 1
		) AND state IN ('waiting', 'failed')
		RETURNING `+columns, accountID, int64(uid))
	s, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scheduled{}, st.missingOrBusy(ctx, accountID, uid, "delete")
	}
	if err != nil {
		return Scheduled{}, fmt.Errorf("schedule: delete: %w", err)
	}
	return s, nil
}
