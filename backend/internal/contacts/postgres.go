package contacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/emersion/go-vcard"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresBook is the address book Eigenpost keeps for a person whose mail server has none.
type PostgresBook struct {
	pool   *pgxpool.Pool
	userID string
}

// NewPostgresBook is userID's address book in pool.
func NewPostgresBook(pool *pgxpool.Pool, userID string) *PostgresBook {
	return &PostgresBook{pool: pool, userID: userID}
}

// List implements Book.
func (b *PostgresBook) List(ctx context.Context) ([]Contact, error) {
	rows, err := b.pool.Query(ctx, `SELECT vcard FROM contacts WHERE user_id = $1`, b.userID)
	if err != nil {
		return nil, fmt.Errorf("contacts: list: %w", err)
	}
	defer rows.Close()
	list := []Contact{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("contacts: list: scan: %w", err)
		}
		card, err := vcard.NewDecoder(bytes.NewBufferString(raw)).Decode()
		if err != nil {
			return nil, fmt.Errorf("contacts: list: stored card: %w", err)
		}
		if c, ok := FromCard(card); ok {
			list = append(list, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("contacts: list: %w", err)
	}
	Sort(list)
	return list, nil
}

// Save implements Book.
func (b *PostgresBook) Save(ctx context.Context, c Contact) (Contact, error) {
	c = c.withID()
	var raw bytes.Buffer
	if err := vcard.NewEncoder(&raw).Encode(c.Card()); err != nil {
		return Contact{}, fmt.Errorf("contacts: save: %w", err)
	}
	_, err := b.pool.Exec(ctx, `
		INSERT INTO contacts (user_id, id, name, addresses, vcard, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (user_id, id) DO UPDATE
		SET name = EXCLUDED.name, addresses = EXCLUDED.addresses, vcard = EXCLUDED.vcard, updated_at = now()`,
		b.userID, c.ID, c.Name, c.Addresses, raw.String())
	if err != nil {
		return Contact{}, fmt.Errorf("contacts: save: %w", err)
	}
	saved, ok := FromCard(c.Card())
	if !ok {
		return Contact{}, errors.New("contacts: save: a contact needs an address")
	}
	return saved, nil
}

// Delete implements Book.
func (b *PostgresBook) Delete(ctx context.Context, id string) error {
	if _, err := b.pool.Exec(ctx, `DELETE FROM contacts WHERE user_id = $1 AND id = $2`, b.userID, id); err != nil {
		return fmt.Errorf("contacts: delete: %w", err)
	}
	return nil
}
