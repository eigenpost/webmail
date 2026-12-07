// Package contacts is a person's address book, kept by their mail server where it has one and by
// Eigenpost elsewhere. Each contact is held as its whole vCard, so fields Eigenpost doesn't show survive an
// edit.
package contacts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/emersion/go-vcard"
)

// ErrNotFound reports a contact that isn't in the address book.
var ErrNotFound = errors.New("contacts: not found")

// Book is one person's address book.
type Book interface {
	// List returns every contact, sorted by name.
	List(ctx context.Context) ([]Contact, error)
	// Save writes c, creating it when it is new.
	Save(ctx context.Context, c Contact) (Contact, error)
	// Delete removes the contact with id; one already gone is not an error.
	Delete(ctx context.Context, id string) error
}

// Contact is what Eigenpost shows of a vCard, with the card itself kept alongside.
type Contact struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Note      string   `json:"note"`

	card vcard.Card
	// href is where a server keeps the card, empty for a new one.
	href string
}

// New is a contact that isn't saved yet.
func New(name string, addresses []string, note string) Contact {
	return Contact{Name: name, Addresses: addresses, Note: note}
}

// WithEdits returns c with Eigenpost's three fields replaced, keeping the rest of its card.
func (c Contact) WithEdits(name string, addresses []string, note string) Contact {
	c.Name, c.Addresses, c.Note = name, addresses, note
	return c
}

// FromCard reads a vCard; ok is false for a card without an address.
func FromCard(card vcard.Card) (c Contact, ok bool) {
	c = Contact{card: card, ID: card.Value(vcard.FieldUID), Note: card.Value(vcard.FieldNote)}
	c.Name = strings.TrimSpace(card.PreferredValue(vcard.FieldFormattedName))
	if c.Name == "" {
		if n := card.Name(); n != nil {
			c.Name = strings.TrimSpace(strings.Join([]string{n.GivenName, n.FamilyName}, " "))
		}
	}
	seen := map[string]bool{}
	for _, field := range card[vcard.FieldEmail] {
		address := strings.ToLower(strings.TrimSpace(field.Value))
		if address != "" && !seen[address] {
			seen[address] = true
			c.Addresses = append(c.Addresses, address)
		}
	}
	return c, len(c.Addresses) > 0
}

// Card is c as a vCard: its original card with Eigenpost's fields written in, or a new one.
func (c Contact) Card() vcard.Card {
	card := vcard.Card{}
	for key, fields := range c.card {
		card[key] = append([]*vcard.Field(nil), fields...)
	}
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "3.0")
	}
	if card.Value(vcard.FieldUID) == "" {
		card.SetValue(vcard.FieldUID, c.ID)
	}
	name := c.Name
	if name == "" && len(c.Addresses) > 0 {
		name = c.Addresses[0]
	}
	card.SetValue(vcard.FieldFormattedName, name)
	if card.Name() == nil {
		card.SetName(&vcard.Name{GivenName: name})
	}
	// An address that stays keeps its own field, with whatever type it was marked as.
	kept := map[string]*vcard.Field{}
	for _, field := range card[vcard.FieldEmail] {
		kept[strings.ToLower(strings.TrimSpace(field.Value))] = field
	}
	emails := make([]*vcard.Field, 0, len(c.Addresses))
	for _, address := range c.Addresses {
		if field, ok := kept[address]; ok {
			emails = append(emails, field)
		} else {
			emails = append(emails, &vcard.Field{Value: address})
		}
	}
	card[vcard.FieldEmail] = emails
	if c.Note == "" {
		delete(card, vcard.FieldNote)
	} else {
		card.SetValue(vcard.FieldNote, c.Note)
	}
	return card
}

// withID gives a new contact an id.
func (c Contact) withID() Contact {
	if c.ID == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		c.ID = hex.EncodeToString(b)
	}
	return c
}

// Sort orders contacts by name, then first address.
func Sort(list []Contact) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if a != b {
			return a < b
		}
		return first(list[i]) < first(list[j])
	})
}

func first(c Contact) string {
	if len(c.Addresses) == 0 {
		return ""
	}
	return c.Addresses[0]
}

// Matches reports whether q is part of c's name or one of its addresses, ignoring case.
func Matches(c Contact, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" || strings.Contains(strings.ToLower(c.Name), q) {
		return true
	}
	for _, address := range c.Addresses {
		if strings.Contains(address, q) {
			return true
		}
	}
	return false
}

// ReadCards decodes up to max cards from r.
func ReadCards(r io.Reader, max int) ([]vcard.Card, error) {
	dec := vcard.NewDecoder(r)
	var cards []vcard.Card
	for {
		card, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			return cards, nil
		}
		if err != nil {
			return nil, fmt.Errorf("contacts: read vCard: %w", err)
		}
		if len(cards) == max {
			return nil, ErrTooMany
		}
		cards = append(cards, card)
	}
}

// ErrTooMany reports an import over the limit.
var ErrTooMany = errors.New("contacts: too many cards")

// WriteCards encodes every contact as one vCard file.
func WriteCards(w io.Writer, list []Contact) error {
	enc := vcard.NewEncoder(w)
	for _, c := range list {
		if err := enc.Encode(c.Card()); err != nil {
			return fmt.Errorf("contacts: write vCard: %w", err)
		}
	}
	return nil
}
