//go:build integration

package contacts

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/emersion/go-vcard"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cards an import held for an address join its owner's book once, leaving
// a contact the book already has as it is.
func TestClaimImported_Integration(t *testing.T) {
	url := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EIGENPOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Error(err)
		}
	})
	address := "alice-" + userID + "@example.com"

	book := NewPostgresBook(pool, userID)
	if _, err := book.Save(ctx, Contact{ID: "same", Name: "Kept", Addresses: []string{"kept@example.net"}}); err != nil {
		t.Fatal(err)
	}
	card := func(uid, name, email string) vcard.Card {
		c := vcard.Card{}
		if uid != "" {
			c.SetValue(vcard.FieldUID, uid)
		}
		c.SetValue(vcard.FieldFormattedName, name)
		c.SetValue(vcard.FieldEmail, email)
		return c
	}
	held := []Imported{
		{ID: "same", Card: card("same", "Replaced", "other@example.net")},
		{ID: "no-uid.vcf", Card: card("", "Carol", "carol@example.net")},
	}
	if err := HoldImported(ctx, pool, address, held); err != nil {
		t.Fatal(err)
	}
	added, err := ClaimImported(ctx, pool, userID, address)
	if err != nil || added != 1 {
		t.Fatalf("claim: %d, %v", added, err)
	}
	list, err := book.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, c := range list {
		names = append(names, c.ID+" "+c.Name)
	}
	if want := []string{"no-uid.vcf Carol", "same Kept"}; !slices.Equal(names, want) {
		t.Errorf("book = %q, want %q", names, want)
	}
	if again, err := ClaimImported(ctx, pool, userID, address); err != nil || again != 0 {
		t.Errorf("second claim: %d, %v", again, err)
	}
}
