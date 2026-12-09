package settings

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRows keeps the settings in the operator_settings table.
type PostgresRows struct {
	Pool *pgxpool.Pool
}

// ListSettings implements Rows.
func (p *PostgresRows) ListSettings(ctx context.Context) ([]Row, error) {
	rows, err := p.Pool.Query(ctx, `SELECT key, value, sealed, invitations_sealed, updated_at, coalesce(updated_by::text, '') FROM operator_settings ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("settings: postgres: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Row, error) {
		var row Row
		var value []byte
		err := r.Scan(&row.Key, &value, &row.Sealed, &row.InvitationsSealed, &row.UpdatedAt, &row.UpdatedBy)
		row.Value = value
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("settings: postgres: list: %w", err)
	}
	return out, nil
}

// PutSetting implements Rows: the row replaces any earlier one for its key.
func (p *PostgresRows) PutSetting(ctx context.Context, row Row) error {
	var by any
	if row.UpdatedBy != "" {
		by = row.UpdatedBy
	}
	_, err := p.Pool.Exec(ctx, `INSERT INTO operator_settings (key, value, sealed, invitations_sealed, updated_at, updated_by)
		VALUES ($1, $2::jsonb, $3, $4, now(), $5::uuid)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, sealed = excluded.sealed,
			invitations_sealed = excluded.invitations_sealed,
			updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		row.Key, string(row.Value), row.Sealed, row.InvitationsSealed, by)
	if err != nil {
		return fmt.Errorf("settings: postgres: put: %w", err)
	}
	return nil
}

// DeleteSetting implements Rows.
func (p *PostgresRows) DeleteSetting(ctx context.Context, key string) (bool, error) {
	tag, err := p.Pool.Exec(ctx, `DELETE FROM operator_settings WHERE key = $1`, key)
	if err != nil {
		return false, fmt.Errorf("settings: postgres: delete: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
