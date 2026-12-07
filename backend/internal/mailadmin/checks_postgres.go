package mailadmin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StoredCheck is a domain's last DNS check as kept between restarts.
type StoredCheck struct {
	Domain string
	Checks []MoxCheck
	At     time.Time
}

// PostgresChecks keeps each domain's last DNS check in the domain_checks
// table, so the dashboard shows it after a restart without checking again.
type PostgresChecks struct {
	Pool *pgxpool.Pool
}

// LoadDomainChecks returns every domain's kept check.
func (p *PostgresChecks) LoadDomainChecks(ctx context.Context) ([]StoredCheck, error) {
	rows, err := p.Pool.Query(ctx, `SELECT domain, checks, checked_at FROM domain_checks`)
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: load checks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (StoredCheck, error) {
		var c StoredCheck
		var raw []byte
		if err := r.Scan(&c.Domain, &raw, &c.At); err != nil {
			return c, err
		}
		if err := json.Unmarshal(raw, &c.Checks); err != nil {
			return c, fmt.Errorf("checks of %s: %w", c.Domain, err)
		}
		return c, nil
	})
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: load checks: %w", err)
	}
	return out, nil
}

// SaveDomainChecks keeps the domain's check, replacing any earlier one.
func (p *PostgresChecks) SaveDomainChecks(ctx context.Context, domain string, checks []MoxCheck, at time.Time) error {
	if checks == nil {
		checks = []MoxCheck{}
	}
	raw, err := json.Marshal(checks)
	if err != nil {
		return fmt.Errorf("mailadmin: postgres: save checks: %w", err)
	}
	_, err = p.Pool.Exec(ctx, `INSERT INTO domain_checks (domain, checks, checked_at) VALUES ($1, $2, $3)
		ON CONFLICT (domain) DO UPDATE SET checks = excluded.checks, checked_at = excluded.checked_at`, domain, raw, at)
	if err != nil {
		return fmt.Errorf("mailadmin: postgres: save checks: %w", err)
	}
	return nil
}

// DeleteDomainChecks removes a domain's kept check, such as a removed domain's.
func (p *PostgresChecks) DeleteDomainChecks(ctx context.Context, domain string) error {
	if _, err := p.Pool.Exec(ctx, `DELETE FROM domain_checks WHERE domain = $1`, domain); err != nil {
		return fmt.Errorf("mailadmin: postgres: delete checks: %w", err)
	}
	return nil
}
