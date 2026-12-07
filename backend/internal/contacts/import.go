package contacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Imported is one card read from another server, with the id it is kept under.
type Imported struct {
	ID   string
	Card vcard.Card
}

// ReadAllCardDAV reads every card in every address book username has at url, at most max of them
// (ErrTooMany beyond). Cards without an address are left out, as the address book shows none.
func ReadAllCardDAV(ctx context.Context, url, username, password string, max int) ([]Imported, error) {
	httpClient := webdav.HTTPClientWithBasicAuth(&http.Client{Timeout: time.Minute, CheckRedirect: sameServer}, username, password)
	client, err := carddav.NewClient(httpClient, url)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	principal, err := client.FindCurrentUserPrincipal(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	home, err := client.FindAddressBookHomeSet(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	books, err := client.FindAddressBooks(ctx, home)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var out []Imported
	seen := map[string]bool{}
	for _, book := range books {
		objects, err := client.QueryAddressBook(ctx, book.Path, &carddav.AddressBookQuery{
			DataRequest: carddav.AddressDataRequest{AllProp: true},
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		for _, object := range objects {
			if _, ok := FromCard(object.Card); !ok {
				continue
			}
			id := object.Card.Value(vcard.FieldUID)
			if id == "" {
				id = strings.TrimSuffix(path.Base(object.Path), ".vcf")
			}
			// The same card in two books is one contact.
			if seen[id] {
				continue
			}
			if len(out) == max {
				return nil, ErrTooMany
			}
			seen[id] = true
			out = append(out, Imported{ID: id, Card: Normalized(object.Card)})
		}
	}
	return out, nil
}

// Normalized is card as it can be stored: servers send cards without VERSION,
// which a vCard must carry, and such a card is read as version 3.0, the
// version CardDAV assumes. card itself is left as it is.
func Normalized(card vcard.Card) vcard.Card {
	if card.Value(vcard.FieldVersion) != "" {
		return card
	}
	out := make(vcard.Card, len(card)+1)
	for key, fields := range card {
		out[key] = fields
	}
	out.SetValue(vcard.FieldVersion, "3.0")
	return out
}

// HoldImported keeps cards for address until its owner next opens the address book Eigenpost keeps
// (ClaimImported). A card already held under the same id is replaced.
func HoldImported(ctx context.Context, pool *pgxpool.Pool, address string, cards []Imported) error {
	batch := &pgx.Batch{}
	for _, c := range cards {
		var raw bytes.Buffer
		if err := vcard.NewEncoder(&raw).Encode(Normalized(c.Card)); err != nil {
			return fmt.Errorf("contacts: hold: %w", err)
		}
		batch.Queue(`
			INSERT INTO import_contacts (address, id, vcard) VALUES ($1, $2, $3)
			ON CONFLICT (address, id) DO UPDATE SET vcard = EXCLUDED.vcard`,
			strings.ToLower(address), c.ID, raw.String())
	}
	if err := pool.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("contacts: hold: %w", err)
	}
	return nil
}

// ClaimImported moves the cards held for address into userID's address book and returns how many
// were added. A card whose id the book already has is left as the book has it.
func ClaimImported(ctx context.Context, pool *pgxpool.Pool, userID, address string) (int, error) {
	if address == "" {
		return 0, nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("contacts: claim: %w", err)
	}
	added, err := claim(ctx, tx, userID, strings.ToLower(address))
	if err != nil {
		return 0, errors.Join(err, rollback(ctx, tx))
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("contacts: claim: %w", err)
	}
	return added, nil
}

func claim(ctx context.Context, tx pgx.Tx, userID, address string) (int, error) {
	rows, err := tx.Query(ctx, `DELETE FROM import_contacts WHERE address = $1 RETURNING id, vcard`, address)
	if err != nil {
		return 0, fmt.Errorf("contacts: claim: %w", err)
	}
	type held struct{ id, raw string }
	var all []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.id, &h.raw); err != nil {
			rows.Close()
			return 0, fmt.Errorf("contacts: claim: scan: %w", err)
		}
		all = append(all, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("contacts: claim: %w", err)
	}
	added := 0
	for _, h := range all {
		card, err := vcard.NewDecoder(bytes.NewBufferString(h.raw)).Decode()
		if err != nil {
			return 0, fmt.Errorf("contacts: claim: held card: %w", err)
		}
		c, ok := FromCard(card)
		if !ok {
			continue
		}
		if c.ID == "" {
			c.ID = h.id
		}
		var raw bytes.Buffer
		if err := vcard.NewEncoder(&raw).Encode(c.Card()); err != nil {
			return 0, fmt.Errorf("contacts: claim: %w", err)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO contacts (user_id, id, name, addresses, vcard, updated_at)
			VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (user_id, id) DO NOTHING`,
			userID, c.ID, c.Name, c.Addresses, raw.String())
		if err != nil {
			return 0, fmt.Errorf("contacts: claim: %w", err)
		}
		added += int(tag.RowsAffected())
	}
	return added, nil
}

// rollback undoes tx after a failure; one that fails is reported with it.
func rollback(ctx context.Context, tx pgx.Tx) error {
	if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return fmt.Errorf("contacts: claim: rollback: %w", err)
	}
	return nil
}
