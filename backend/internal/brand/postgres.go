package brand

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRows keeps the dashboard's brands in the brands table and what
// each is given to in brand_assignments.
type PostgresRows struct {
	Pool *pgxpool.Pool
}

// The assignment kinds in brand_assignments.
const (
	kindHost   = "host"
	kindDomain = "domain"
	kindUser   = "user"
)

// brandsNameKey is the unique index on the brands' names, in any case.
const brandsNameKey = "brands_name_key"

// nameTaken turns a unique violation of the brands' names into ErrNameTaken.
func nameTaken(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == brandsNameKey {
		return ErrNameTaken
	}
	return err
}

// ListBrands implements Rows.
func (p *PostgresRows) ListBrands(ctx context.Context) ([]Row, error) {
	rows, err := p.Pool.Query(ctx, `SELECT id::text, name, coalesce(accent, ''), coalesce(radius, ''), logo, coalesce(logo_type, ''),
		updated_at, coalesce(updated_by::text, '') FROM brands ORDER BY lower(name), id`)
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Row, error) {
		var row Row
		err := r.Scan(&row.ID, &row.Name, &row.Accent, &row.Radius, &row.Logo, &row.LogoType, &row.UpdatedAt, &row.UpdatedBy)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list: %w", err)
	}
	byID := make(map[string]*Row, len(out))
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	assigned, err := p.Pool.Query(ctx, `SELECT brand_id::text, kind, name FROM brand_assignments ORDER BY kind, name`)
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list assignments: %w", err)
	}
	var id, kind, name string
	_, err = pgx.ForEachRow(assigned, []any{&id, &kind, &name}, func() error {
		row := byID[id]
		if row == nil {
			// Made between the two reads; the next reload has it.
			return nil
		}
		switch kind {
		case kindHost:
			row.Hosts = append(row.Hosts, name)
		case kindDomain:
			row.Domains = append(row.Domains, name)
		case kindUser:
			row.Users = append(row.Users, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list assignments: %w", err)
	}
	return out, nil
}

// logoColumns are the logo and its type as stored: both or neither.
func logoColumns(row Row) ([]byte, any) {
	if len(row.Logo) == 0 {
		return nil, nil
	}
	return row.Logo, row.LogoType
}

// updatedBy is the user column, NULL for none.
func updatedBy(row Row) any {
	if row.UpdatedBy == "" {
		return nil
	}
	return row.UpdatedBy
}

// CreateBrand implements Rows.
func (p *PostgresRows) CreateBrand(ctx context.Context, row Row) (string, error) {
	logo, logoType := logoColumns(row)
	var id string
	err := p.Pool.QueryRow(ctx, `INSERT INTO brands (name, accent, radius, logo, logo_type, updated_at, updated_by)
		VALUES ($1, nullif($2, ''), nullif($3, ''), $4, $5, now(), $6::uuid) RETURNING id::text`,
		row.Name, row.Accent, row.Radius, logo, logoType, updatedBy(row)).Scan(&id)
	if err := nameTaken(err); errors.Is(err, ErrNameTaken) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("brand: postgres: create: %w", err)
	}
	return id, nil
}

// UpdateBrand implements Rows.
func (p *PostgresRows) UpdateBrand(ctx context.Context, row Row) error {
	logo, logoType := logoColumns(row)
	tag, err := p.Pool.Exec(ctx, `UPDATE brands SET name = $2, accent = nullif($3, ''), radius = nullif($4, ''),
		logo = $5, logo_type = $6, updated_at = now(), updated_by = $7::uuid WHERE id::text = $1`,
		row.ID, row.Name, row.Accent, row.Radius, logo, logoType, updatedBy(row))
	if err := nameTaken(err); errors.Is(err, ErrNameTaken) {
		return err
	}
	if err != nil {
		return fmt.Errorf("brand: postgres: update: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoBrand
	}
	return nil
}

// DeleteBrand implements Rows; its assignments go with it.
func (p *PostgresRows) DeleteBrand(ctx context.Context, id string) (bool, error) {
	tag, err := p.Pool.Exec(ctx, `DELETE FROM brands WHERE id::text = $1`, id)
	if err != nil {
		return false, fmt.Errorf("brand: postgres: delete: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// AssignBrand implements Rows, in one transaction, so a host, domain or user
// is never without the brand it is moving to.
func (p *PostgresRows) AssignBrand(ctx context.Context, id string, hosts, domains, users []string) error {
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		// Locking the brand keeps it from being deleted meanwhile.
		var found string
		err := tx.QueryRow(ctx, `SELECT id::text FROM brands WHERE id::text = $1 FOR UPDATE`, id).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoBrand
		}
		if err != nil {
			return fmt.Errorf("brand: postgres: assign: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM brand_assignments WHERE brand_id = $1::uuid`, found); err != nil {
			return fmt.Errorf("brand: postgres: assign: %w", err)
		}
		for kind, names := range map[string][]string{kindHost: hosts, kindDomain: domains, kindUser: users} {
			if len(names) == 0 {
				continue
			}
			// Each name moves here from whichever brand had it.
			if _, err := tx.Exec(ctx, `INSERT INTO brand_assignments (kind, name, brand_id)
				SELECT $1, unnest($2::text[]), $3::uuid
				ON CONFLICT (kind, name) DO UPDATE SET brand_id = excluded.brand_id`, kind, names, found); err != nil {
				return fmt.Errorf("brand: postgres: assign %s: %w", kind, err)
			}
		}
		return nil
	})
}
