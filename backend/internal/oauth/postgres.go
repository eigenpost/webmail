package oauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresClients keeps registered clients in the oauth_clients table.
type PostgresClients struct {
	pool *pgxpool.Pool
}

// NewPostgresClients wraps an already-configured connection pool.
func NewPostgresClients(pool *pgxpool.Pool) *PostgresClients {
	return &PostgresClients{pool: pool}
}

var _ ClientStore = (*PostgresClients)(nil)

// CreateClient implements ClientStore.
func (s *PostgresClients) CreateClient(ctx context.Context, c Client) (Client, error) {
	err := s.pool.QueryRow(ctx,
		`INSERT INTO oauth_clients (client_id, client_name, redirect_uris) VALUES ($1, $2, $3) RETURNING created_at`,
		c.ID, c.Name, c.RedirectURIs,
	).Scan(&c.CreatedAt)
	if err != nil {
		return Client{}, fmt.Errorf("oauth: postgres: create client: %w", err)
	}
	return c, nil
}

// GetClient implements ClientStore.
func (s *PostgresClients) GetClient(ctx context.Context, id string) (Client, error) {
	c := Client{ID: id}
	err := s.pool.QueryRow(ctx,
		`SELECT client_name, redirect_uris, created_at FROM oauth_clients WHERE client_id = $1`, id,
	).Scan(&c.Name, &c.RedirectURIs, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Client{}, ErrClientNotFound
	}
	if err != nil {
		return Client{}, fmt.Errorf("oauth: postgres: get client: %w", err)
	}
	return c, nil
}
