package setup

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore keeps the state in the setup_state table, whose one row has
// id 1.
type PostgresStore struct {
	Pool *pgxpool.Pool
}

// Load implements Store.
func (p *PostgresStore) Load(ctx context.Context) (State, bool, error) {
	var st State
	var server *string
	err := p.Pool.QueryRow(ctx, `SELECT step, server, code_hash FROM setup_state WHERE id = 1`).Scan(&st.Step, &server, &st.CodeHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, fmt.Errorf("postgres: load: %w", err)
	}
	if server != nil {
		st.Server = *server
	}
	return st, true, nil
}

// Init implements Store.
func (p *PostgresStore) Init(ctx context.Context, step string) error {
	_, err := p.Pool.Exec(ctx, `INSERT INTO setup_state (id, step, finished_at)
		VALUES (1, $1, CASE WHEN $1 = 'done' THEN now() END) ON CONFLICT (id) DO NOTHING`, step)
	if err != nil {
		return fmt.Errorf("postgres: init: %w", err)
	}
	return nil
}

// People implements Store.
func (p *PostgresStore) People(ctx context.Context) (users, administrators bool, err error) {
	err = p.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users), EXISTS (SELECT 1 FROM users WHERE is_administrator)`).Scan(&users, &administrators)
	if err != nil {
		return false, false, fmt.Errorf("postgres: people: %w", err)
	}
	return users, administrators, nil
}

// SetCode implements Store.
func (p *PostgresStore) SetCode(ctx context.Context, hash []byte) error {
	if _, err := p.Pool.Exec(ctx, `UPDATE setup_state SET code_hash = $1 WHERE id = 1 AND step <> 'done'`, hash); err != nil {
		return fmt.Errorf("postgres: set code: %w", err)
	}
	return nil
}

// Advance implements Store.
func (p *PostgresStore) Advance(ctx context.Context, from []string, to, server string) (bool, error) {
	tag, err := p.Pool.Exec(ctx, `UPDATE setup_state SET step = $2, server = coalesce(nullif($3, ''), server)
		WHERE id = 1 AND step = ANY($1)`, from, to, server)
	if err != nil {
		return false, fmt.Errorf("postgres: advance: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// Claim implements Store. The row lock orders two claims: the second sees
// the first's administrator and the step past this one.
func (p *PostgresStore) Claim(ctx context.Context, userID string) (err error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: claim: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err == nil {
			err = fmt.Errorf("postgres: claim: rollback: %w", rbErr)
		}
	}()
	var step string
	if err := tx.QueryRow(ctx, `SELECT step FROM setup_state WHERE id = 1 FOR UPDATE`).Scan(&step); err != nil {
		return fmt.Errorf("postgres: claim: %w", err)
	}
	if step != StepCode && step != StepServer && step != StepAdministrator {
		return ErrDone
	}
	var admins bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE is_administrator)`).Scan(&admins); err != nil {
		return fmt.Errorf("postgres: claim: %w", err)
	}
	if admins {
		return ErrDone
	}
	tag, err := tx.Exec(ctx, `UPDATE users SET is_administrator = true WHERE id = $1`, userID)
	if err != nil {
		return fmt.Errorf("postgres: claim: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("postgres: claim: no user %s", userID)
	}
	if _, err := tx.Exec(ctx, `UPDATE setup_state SET step = 'signin' WHERE id = 1`); err != nil {
		return fmt.Errorf("postgres: claim: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: claim: commit: %w", err)
	}
	return nil
}

// Finish implements Store.
func (p *PostgresStore) Finish(ctx context.Context) error {
	if _, err := p.Pool.Exec(ctx, `UPDATE setup_state SET step = 'done', finished_at = now(), code_hash = NULL WHERE id = 1 AND step <> 'done'`); err != nil {
		return fmt.Errorf("postgres: finish: %w", err)
	}
	return nil
}
