package brand

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/config"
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
	rows, err := p.Pool.Query(ctx, `SELECT id::text, name, coalesce(accent, ''), coalesce(accent_dark, ''), coalesce(radius, ''),
		logo, coalesce(logo_type, ''), logo_dark, coalesce(logo_dark_type, ''), icon, favicon, coalesce(favicon_type, ''),
		surfaces, surfaces_light, coalesce(logo_height, 0), coalesce(language, ''), updated_at, coalesce(updated_by::text, '')
		FROM brands ORDER BY lower(name), id`)
	if err != nil {
		return nil, fmt.Errorf("brand: postgres: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Row, error) {
		var row Row
		err := r.Scan(&row.ID, &row.Name, &row.Accent, &row.AccentDark, &row.Radius, &row.Logo, &row.LogoType,
			&row.LogoDark, &row.LogoDarkType, &row.Icon, &row.Favicon, &row.FaviconType,
			&row.Surfaces, &row.SurfacesLight, &row.LogoHeight, &row.Language, &row.UpdatedAt, &row.UpdatedBy)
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

// fileColumns are a file and its type as stored: both or neither.
func fileColumns(data []byte, contentType string) ([]byte, any) {
	if len(data) == 0 {
		return nil, nil
	}
	return data, contentType
}

// orNull is v, or NULL when it is the zero value.
func orNull[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// surfacesColumn is a surfaces object as stored, NULL for none.
func surfacesColumn(s *config.BrandSurfaces) any {
	if s == nil {
		return nil
	}
	return s
}

// columns are the row's settings in the order CreateBrand and UpdateBrand
// write them, after the name.
func (row Row) columns() []any {
	logo, logoType := fileColumns(row.Logo, row.LogoType)
	logoDark, logoDarkType := fileColumns(row.LogoDark, row.LogoDarkType)
	favicon, faviconType := fileColumns(row.Favicon, row.FaviconType)
	var icon []byte
	if len(row.Icon) > 0 {
		icon = row.Icon
	}
	return []any{
		row.Accent, row.AccentDark, row.Radius, logo, logoType, logoDark, logoDarkType, icon, favicon, faviconType,
		surfacesColumn(row.Surfaces), surfacesColumn(row.SurfacesLight), orNull(row.LogoHeight), orNull(row.Language), orNull(row.UpdatedBy),
	}
}

// CreateBrand implements Rows.
func (p *PostgresRows) CreateBrand(ctx context.Context, row Row) (string, error) {
	var id string
	err := p.Pool.QueryRow(ctx, `INSERT INTO brands (name, accent, accent_dark, radius, logo, logo_type, logo_dark, logo_dark_type,
			icon, favicon, favicon_type, surfaces, surfaces_light, logo_height, language, updated_at, updated_by)
		VALUES ($1, nullif($2, ''), nullif($3, ''), nullif($4, ''), $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, now(), $16::uuid)
		RETURNING id::text`, append([]any{row.Name}, row.columns()...)...).Scan(&id)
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
	tag, err := p.Pool.Exec(ctx, `UPDATE brands SET name = $1, accent = nullif($2, ''), accent_dark = nullif($3, ''),
			radius = nullif($4, ''), logo = $5, logo_type = $6, logo_dark = $7, logo_dark_type = $8, icon = $9,
			favicon = $10, favicon_type = $11, surfaces = $12, surfaces_light = $13, logo_height = $14,
			language = $15, updated_at = now(), updated_by = $16::uuid
		WHERE id::text = $17`, append(append([]any{row.Name}, row.columns()...), row.ID)...)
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
