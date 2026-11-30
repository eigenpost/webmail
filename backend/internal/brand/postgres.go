package brand

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRows keeps the dashboard's brands in the domain_brands table.
type PostgresRows struct {
	Pool *pgxpool.Pool
}

// ListBrands implements Rows.
func (p *PostgresRows) ListBrands(ctx context.Context) ([]Row, error) {
	rows, err := p.Pool.Query(ctx, `SELECT domain, name, coalesce(accent, ''), coalesce(radius, ''), logo, coalesce(logo_type, ''),
		updated_at, coalesce(updated_by::text, '') FROM domain_brands ORDER BY domain`)
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Row, error) {
		var row Row
		err := r.Scan(&row.Domain, &row.Name, &row.Accent, &row.Radius, &row.Logo, &row.LogoType, &row.UpdatedAt, &row.UpdatedBy)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list: %w", err)
	}
	return out, nil
}

// PutBrand implements Rows: the row replaces any earlier one for its domain.
func (p *PostgresRows) PutBrand(ctx context.Context, row Row) error {
	var logoType, by any
	if len(row.Logo) > 0 {
		logoType = row.LogoType
	} else {
		row.Logo = nil
	}
	if row.UpdatedBy != "" {
		by = row.UpdatedBy
	}
	_, err := p.Pool.Exec(ctx, `INSERT INTO domain_brands (domain, name, accent, radius, logo, logo_type, updated_at, updated_by)
		VALUES ($1, $2, nullif($3, ''), nullif($4, ''), $5, $6, now(), $7::uuid)
		ON CONFLICT (domain) DO UPDATE SET name = excluded.name, accent = excluded.accent, radius = excluded.radius,
			logo = excluded.logo, logo_type = excluded.logo_type, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		row.Domain, row.Name, row.Accent, row.Radius, row.Logo, logoType, by)
	if err != nil {
		return fmt.Errorf("brand: postgres: put: %w", err)
	}
	return nil
}

// DeleteBrand implements Rows.
func (p *PostgresRows) DeleteBrand(ctx context.Context, domain string) (bool, error) {
	tag, err := p.Pool.Exec(ctx, `DELETE FROM domain_brands WHERE domain = $1`, domain)
	if err != nil {
		return false, fmt.Errorf("brand: postgres: delete: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
