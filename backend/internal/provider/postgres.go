package provider

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresSettings keeps the dashboard's registrations in the
// provider_settings table.
type PostgresSettings struct {
	Pool *pgxpool.Pool
}

// ListSettings implements Settings.
func (p *PostgresSettings) ListSettings(ctx context.Context) ([]Setting, error) {
	rows, err := p.Pool.Query(ctx, `SELECT provider, client_id, secret_sealed, coalesce(tenant, ''), updated_at, coalesce(updated_by::text, '')
		FROM provider_settings ORDER BY provider`)
	if err != nil {
		return nil, fmt.Errorf("provider: postgres: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Setting, error) {
		var s Setting
		err := r.Scan(&s.Provider, &s.ClientID, &s.SecretSealed, &s.Tenant, &s.UpdatedAt, &s.UpdatedBy)
		return s, err
	})
	if err != nil {
		return nil, fmt.Errorf("provider: postgres: list: %w", err)
	}
	return out, nil
}

// PutSetting implements Settings: it replaces any earlier registration.
func (p *PostgresSettings) PutSetting(ctx context.Context, s Setting) error {
	var by any
	if s.UpdatedBy != "" {
		by = s.UpdatedBy
	}
	_, err := p.Pool.Exec(ctx, `INSERT INTO provider_settings (provider, client_id, secret_sealed, tenant, updated_at, updated_by)
		VALUES ($1, $2, $3, nullif($4, ''), now(), $5::uuid)
		ON CONFLICT (provider) DO UPDATE SET client_id = excluded.client_id, secret_sealed = excluded.secret_sealed,
			tenant = excluded.tenant, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		s.Provider, s.ClientID, s.SecretSealed, s.Tenant, by)
	if err != nil {
		return fmt.Errorf("provider: postgres: put: %w", err)
	}
	return nil
}

// DeleteSetting implements Settings.
func (p *PostgresSettings) DeleteSetting(ctx context.Context, provider string) (bool, error) {
	tag, err := p.Pool.Exec(ctx, `DELETE FROM provider_settings WHERE provider = $1`, provider)
	if err != nil {
		return false, fmt.Errorf("provider: postgres: delete: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
