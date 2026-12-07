package mailadmin

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DKIMKeyDates is what Eigenpost remembers of one of a domain's DKIM keys, which
// mox keeps no dates for. A zero time is one not known.
type DKIMKeyDates struct {
	// Added is when Eigenpost made the key: a domain check from before then
	// can't have seen its DNS record.
	Added time.Time
	// RemoveAt is when the key, no longer signing, is to be removed.
	RemoveAt time.Time
}

// DKIMKeyRef names one of a domain's DKIM keys.
type DKIMKeyRef struct {
	Domain   string
	Selector string
}

// PostgresDKIM keeps DKIMKeyDates in the dkim_keys table.
type PostgresDKIM struct {
	Pool *pgxpool.Pool
}

// DKIMKeyDates returns the dates kept for the domain's keys, by selector.
func (p *PostgresDKIM) DKIMKeyDates(ctx context.Context, domain string) (map[string]DKIMKeyDates, error) {
	rows, err := p.Pool.Query(ctx, `SELECT selector, added_at, remove_at FROM dkim_keys WHERE domain = $1`, domain)
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: dkim keys: %w", err)
	}
	out := map[string]DKIMKeyDates{}
	var selector string
	var added, removeAt *time.Time
	_, err = pgx.ForEachRow(rows, []any{&selector, &added, &removeAt}, func() error {
		var d DKIMKeyDates
		if added != nil {
			d.Added = *added
		}
		if removeAt != nil {
			d.RemoveAt = *removeAt
		}
		out[selector] = d
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: dkim keys: %w", err)
	}
	return out, nil
}

// SaveDKIMKeyDates keeps dates for the key, replacing any kept before.
func (p *PostgresDKIM) SaveDKIMKeyDates(ctx context.Context, key DKIMKeyRef, dates DKIMKeyDates) error {
	_, err := p.Pool.Exec(ctx, `INSERT INTO dkim_keys (domain, selector, added_at, remove_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (domain, selector) DO UPDATE SET added_at = excluded.added_at, remove_at = excluded.remove_at`,
		key.Domain, key.Selector, nullTime(dates.Added), nullTime(dates.RemoveAt))
	if err != nil {
		return fmt.Errorf("mailadmin: postgres: save dkim key: %w", err)
	}
	return nil
}

// DeleteDKIMKeyDates forgets the key's dates, or, with an empty selector,
// those of all the domain's keys.
func (p *PostgresDKIM) DeleteDKIMKeyDates(ctx context.Context, key DKIMKeyRef) error {
	_, err := p.Pool.Exec(ctx, `DELETE FROM dkim_keys WHERE domain = $1 AND ($2 = '' OR selector = $2)`, key.Domain, key.Selector)
	if err != nil {
		return fmt.Errorf("mailadmin: postgres: delete dkim key: %w", err)
	}
	return nil
}

// DueDKIMRemovals returns the keys whose removal time is at or before now.
func (p *PostgresDKIM) DueDKIMRemovals(ctx context.Context, now time.Time) ([]DKIMKeyRef, error) {
	rows, err := p.Pool.Query(ctx, `SELECT domain, selector FROM dkim_keys WHERE remove_at <= $1 ORDER BY remove_at`, now)
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: due dkim keys: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[DKIMKeyRef])
	if err != nil {
		return nil, fmt.Errorf("mailadmin: postgres: due dkim keys: %w", err)
	}
	return out, nil
}

// nullTime is t for the database, NULL when it is zero.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
