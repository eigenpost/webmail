package calendar

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"

	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits on what one person keeps.
const (
	MaxLinks         = 10
	MaxSubscriptions = 20
)

// Statuses of a linked account.
const (
	LinkOK            = "ok"
	LinkNeedsPassword = "needs_password"
)

var (
	// ErrLinkExists reports linking the same server and user name twice.
	ErrLinkExists = errors.New("calendar: already linked")
	// ErrTooManyLinks reports a link past MaxLinks.
	ErrTooManyLinks = errors.New("calendar: too many linked accounts")
	// ErrSubscriptionExists reports subscribing to the same link twice.
	ErrSubscriptionExists = errors.New("calendar: already subscribed")
	// ErrTooManySubscriptions reports a subscription past MaxSubscriptions.
	ErrTooManySubscriptions = errors.New("calendar: too many subscriptions")
)

// Link is a calendar account linked without mail. Its password is kept apart, sealed.
type Link struct {
	ID       string `json:"id"`
	Address  string `json:"address"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Status   string `json:"status"`
}

// Subscription is a calendar link someone subscribed to.
type Subscription struct {
	ID    string  `json:"id"`
	URL   string  `json:"url"`
	Name  string  `json:"name"`
	Color *string `json:"color"`
}

// Keys seals and opens the stored passwords. *secrets.Keyring implements it.
type Keys interface {
	Seal(plaintext, ad []byte) ([]byte, error)
	Open(ciphertext, ad []byte) ([]byte, error)
}

// Store keeps linked accounts and subscriptions in Postgres, each scoped to its user: a row
// that isn't the caller's reads as ErrNotFound.
type Store struct {
	pool     *pgxpool.Pool
	keys     Keys
	password secrets.Column
}

// NewStore keeps links and subscriptions in pool, sealing link passwords with keys in the
// column password names.
func NewStore(pool *pgxpool.Pool, keys Keys, password secrets.Column) *Store {
	return &Store{pool: pool, keys: keys, password: password}
}

// uuidPattern matches a row id; anything else can't name a row, and would be a query error.
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// newRowID is a random (version 4) UUID, made before the insert because a sealed password's
// associated data names its row.
func newRowID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// withUserLocked runs f in a transaction holding the user's row, so two adds at once can't
// both pass a limit.
func (s *Store) withUserLocked(ctx context.Context, userID string, f func(tx pgx.Tx) error) (err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err == nil {
			err = rbErr
		}
	}()
	var one int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&one); err != nil {
		return err
	}
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const linkColumns = `id, address, url, username, status`

func scanLink(row pgx.Row) (Link, error) {
	var l Link
	err := row.Scan(&l.ID, &l.Address, &l.URL, &l.Username, &l.Status)
	return l, err
}

// Links lists userID's linked accounts, oldest first.
func (s *Store) Links(ctx context.Context, userID string) ([]Link, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+linkColumns+` FROM calendar_links WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("calendar: list links: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Link, error) { return scanLink(r) })
	if err != nil {
		return nil, fmt.Errorf("calendar: list links: %w", err)
	}
	return out, nil
}

// Link returns userID's link id and its password.
func (s *Store) Link(ctx context.Context, userID, id string) (Link, string, error) {
	if !uuidPattern.MatchString(id) {
		return Link{}, "", ErrNotFound
	}
	var sealed []byte
	var l Link
	err := s.pool.QueryRow(ctx, `SELECT `+linkColumns+`, password_encrypted FROM calendar_links WHERE user_id = $1 AND id = $2`, userID, id).
		Scan(&l.ID, &l.Address, &l.URL, &l.Username, &l.Status, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, "", ErrNotFound
	}
	if err != nil {
		return Link{}, "", fmt.Errorf("calendar: read link: %w", err)
	}
	password, err := s.keys.Open(sealed, s.password.AD(l.ID))
	if err != nil {
		return Link{}, "", fmt.Errorf("calendar: open link password: %w", err)
	}
	return l, string(password), nil
}

// AddLink keeps l for userID with its password, refusing an eleventh (ErrTooManyLinks) and
// the same server and user name twice (ErrLinkExists).
func (s *Store) AddLink(ctx context.Context, userID string, l Link, password string) (Link, error) {
	id, err := newRowID()
	if err != nil {
		return Link{}, fmt.Errorf("calendar: add link: %w", err)
	}
	sealed, err := s.keys.Seal([]byte(password), s.password.AD(id))
	if err != nil {
		return Link{}, fmt.Errorf("calendar: seal link password: %w", err)
	}
	var added Link
	err = s.withUserLocked(ctx, userID, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM calendar_links WHERE user_id = $1`, userID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxLinks {
			return ErrTooManyLinks
		}
		added, err = scanLink(tx.QueryRow(ctx, `
			INSERT INTO calendar_links (id, user_id, address, url, username, password_encrypted, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'ok') RETURNING `+linkColumns,
			id, userID, l.Address, l.URL, l.Username, sealed))
		return err
	})
	switch {
	case errors.Is(err, ErrTooManyLinks):
		return Link{}, err
	case uniqueViolation(err):
		return Link{}, ErrLinkExists
	case err != nil:
		return Link{}, fmt.Errorf("calendar: add link: %w", err)
	}
	return added, nil
}

// SetLinkPassword replaces the password of userID's link id, which works again.
func (s *Store) SetLinkPassword(ctx context.Context, userID, id, password string) (Link, error) {
	if !uuidPattern.MatchString(id) {
		return Link{}, ErrNotFound
	}
	sealed, err := s.keys.Seal([]byte(password), s.password.AD(id))
	if err != nil {
		return Link{}, fmt.Errorf("calendar: seal link password: %w", err)
	}
	l, err := scanLink(s.pool.QueryRow(ctx, `
		UPDATE calendar_links SET password_encrypted = $1, status = 'ok' WHERE user_id = $2 AND id = $3
		RETURNING `+linkColumns, sealed, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, fmt.Errorf("calendar: set link password: %w", err)
	}
	return l, nil
}

// SetLinkStatus marks userID's link id LinkOK or LinkNeedsPassword.
func (s *Store) SetLinkStatus(ctx context.Context, userID, id, status string) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `UPDATE calendar_links SET status = $1 WHERE user_id = $2 AND id = $3`, status, userID, id)
	if err != nil {
		return fmt.Errorf("calendar: set link status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteLink forgets userID's link id. Nothing changes on its server.
func (s *Store) DeleteLink(ctx context.Context, userID, id string) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM calendar_links WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return fmt.Errorf("calendar: delete link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

const subscriptionColumns = `id, url, name, color`

func scanSubscription(row pgx.Row) (Subscription, error) {
	var sub Subscription
	err := row.Scan(&sub.ID, &sub.URL, &sub.Name, &sub.Color)
	return sub, err
}

// Subscriptions lists userID's subscriptions, oldest first.
func (s *Store) Subscriptions(ctx context.Context, userID string) ([]Subscription, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+subscriptionColumns+` FROM calendar_subscriptions WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("calendar: list subscriptions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Subscription, error) { return scanSubscription(r) })
	if err != nil {
		return nil, fmt.Errorf("calendar: list subscriptions: %w", err)
	}
	return out, nil
}

// Subscription returns userID's subscription id.
func (s *Store) Subscription(ctx context.Context, userID, id string) (Subscription, error) {
	if !uuidPattern.MatchString(id) {
		return Subscription{}, ErrNotFound
	}
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `SELECT `+subscriptionColumns+` FROM calendar_subscriptions WHERE user_id = $1 AND id = $2`, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	if err != nil {
		return Subscription{}, fmt.Errorf("calendar: read subscription: %w", err)
	}
	return sub, nil
}

// AddSubscription keeps sub for userID, refusing a twenty-first (ErrTooManySubscriptions)
// and the same link twice (ErrSubscriptionExists).
func (s *Store) AddSubscription(ctx context.Context, userID string, sub Subscription) (Subscription, error) {
	id, err := newRowID()
	if err != nil {
		return Subscription{}, fmt.Errorf("calendar: add subscription: %w", err)
	}
	var added Subscription
	err = s.withUserLocked(ctx, userID, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM calendar_subscriptions WHERE user_id = $1`, userID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxSubscriptions {
			return ErrTooManySubscriptions
		}
		added, err = scanSubscription(tx.QueryRow(ctx, `
			INSERT INTO calendar_subscriptions (id, user_id, url, name, color) VALUES ($1, $2, $3, $4, $5)
			RETURNING `+subscriptionColumns, id, userID, sub.URL, sub.Name, sub.Color))
		return err
	})
	switch {
	case errors.Is(err, ErrTooManySubscriptions):
		return Subscription{}, err
	case uniqueViolation(err):
		return Subscription{}, ErrSubscriptionExists
	case err != nil:
		return Subscription{}, fmt.Errorf("calendar: add subscription: %w", err)
	}
	return added, nil
}

// UpdateSubscription renames or recolours userID's subscription id: name when not nil, the
// colour when colorSet (nil removes it).
func (s *Store) UpdateSubscription(ctx context.Context, userID, id string, name, color *string, colorSet bool) (Subscription, error) {
	if !uuidPattern.MatchString(id) {
		return Subscription{}, ErrNotFound
	}
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `
		UPDATE calendar_subscriptions SET name = COALESCE($1, name), color = CASE WHEN $2 THEN $3 ELSE color END
		WHERE user_id = $4 AND id = $5 RETURNING `+subscriptionColumns, name, colorSet, color, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	if err != nil {
		return Subscription{}, fmt.Errorf("calendar: update subscription: %w", err)
	}
	return sub, nil
}

// DeleteSubscription forgets userID's subscription id. It returns the link, and whether any
// other subscription still names it, so a copy no one reads can be dropped.
func (s *Store) DeleteSubscription(ctx context.Context, userID, id string) (link string, stillUsed bool, err error) {
	if !uuidPattern.MatchString(id) {
		return "", false, ErrNotFound
	}
	err = s.pool.QueryRow(ctx, `DELETE FROM calendar_subscriptions WHERE user_id = $1 AND id = $2 RETURNING url`, userID, id).Scan(&link)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, ErrNotFound
	}
	if err != nil {
		return "", false, fmt.Errorf("calendar: delete subscription: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM calendar_subscriptions WHERE url = $1)`, link).Scan(&stillUsed); err != nil {
		return "", false, fmt.Errorf("calendar: delete subscription: %w", err)
	}
	return link, stillUsed, nil
}
