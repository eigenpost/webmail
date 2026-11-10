package contacts

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/carddav"
)

const phoneCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:abc\r\nFN:Alice Doe\r\nN:Doe;Alice;;;\r\n" +
	"EMAIL;TYPE=work:Alice@Example.org\r\nTEL:+1 555 0100\r\nNOTE:met at the fair\r\nEND:VCARD\r\n"

func readOne(t *testing.T, raw string) vcard.Card {
	t.Helper()
	cards, err := ReadCards(strings.NewReader(raw), 10)
	if err != nil || len(cards) != 1 {
		t.Fatalf("ReadCards = %v, %v", cards, err)
	}
	return cards[0]
}

func TestFromCardAndEdit(t *testing.T) {
	c, ok := FromCard(readOne(t, phoneCard))
	if !ok || c.ID != "abc" || c.Name != "Alice Doe" || c.Note != "met at the fair" {
		t.Fatalf("FromCard = %+v, %v", c, ok)
	}
	if len(c.Addresses) != 1 || c.Addresses[0] != "alice@example.org" {
		t.Fatalf("addresses = %v", c.Addresses)
	}
	edited := c.WithEdits("Alice D.", []string{"alice@example.org", "alice@example.net"}, "").Card()
	if edited.Value(vcard.FieldTelephone) != "+1 555 0100" {
		t.Error("the phone number was lost")
	}
	if edited.PreferredValue(vcard.FieldFormattedName) != "Alice D." || edited.Value(vcard.FieldNote) != "" {
		t.Errorf("edits not written: %v", edited)
	}
	if len(edited[vcard.FieldEmail]) != 2 || edited[vcard.FieldEmail][0].Params.Get(vcard.ParamType) != "work" {
		t.Errorf("addresses = %v", edited[vcard.FieldEmail])
	}
}

func TestCardWithoutAddressIsSkipped(t *testing.T) {
	raw := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Nobody\r\nEND:VCARD\r\n"
	if _, ok := FromCard(readOne(t, raw)); ok {
		t.Error("a card without an address became a contact")
	}
}

func TestReadCardsLimit(t *testing.T) {
	if _, err := ReadCards(strings.NewReader(phoneCard+phoneCard), 1); err != ErrTooMany {
		t.Errorf("err = %v, want ErrTooMany", err)
	}
}

func TestExportReadsBack(t *testing.T) {
	c, _ := FromCard(readOne(t, phoneCard))
	var buf bytes.Buffer
	if err := WriteCards(&buf, []Contact{c, New("", []string{"bob@example.net"}, "").withID()}); err != nil {
		t.Fatal(err)
	}
	cards, err := ReadCards(&buf, 10)
	if err != nil || len(cards) != 2 || cards[1].PreferredValue(vcard.FieldFormattedName) != "bob@example.net" {
		t.Fatalf("read back %v, %v", cards, err)
	}
}

// memoryBackend is a one-person CardDAV server.
type memoryBackend struct {
	mu      sync.Mutex
	objects map[string]vcard.Card
}

const (
	principal = "/test/"
	home      = "/test/contacts/"
	book      = "/test/contacts/default/"
)

func (b *memoryBackend) CurrentUserPrincipal(context.Context) (string, error)   { return principal, nil }
func (b *memoryBackend) AddressBookHomeSetPath(context.Context) (string, error) { return home, nil }
func (b *memoryBackend) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	return []carddav.AddressBook{{Path: book, Name: "Contacts"}}, nil
}
func (b *memoryBackend) GetAddressBook(_ context.Context, p string) (*carddav.AddressBook, error) {
	return &carddav.AddressBook{Path: book, Name: "Contacts"}, nil
}
func (b *memoryBackend) CreateAddressBook(context.Context, *carddav.AddressBook) error { return nil }
func (b *memoryBackend) DeleteAddressBook(context.Context, string) error               { return nil }
func (b *memoryBackend) GetAddressObject(_ context.Context, p string, _ *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	card, ok := b.objects[p]
	if !ok {
		return nil, http.ErrMissingFile
	}
	return &carddav.AddressObject{Path: p, Card: card}, nil
}
func (b *memoryBackend) ListAddressObjects(_ context.Context, _ string, _ *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []carddav.AddressObject
	for p, card := range b.objects {
		out = append(out, carddav.AddressObject{Path: p, Card: card})
	}
	return out, nil
}
func (b *memoryBackend) QueryAddressObjects(ctx context.Context, p string, _ *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	return b.ListAddressObjects(ctx, p, nil)
}
func (b *memoryBackend) PutAddressObject(_ context.Context, p string, card vcard.Card, _ *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects[p] = card
	return &carddav.AddressObject{Path: p, Card: card}, nil
}
func (b *memoryBackend) DeleteAddressObject(_ context.Context, p string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, p)
	return nil
}

func TestCardDAVBook(t *testing.T) {
	backend := &memoryBackend{objects: map[string]vcard.Card{path.Join(book, "abc.vcf"): readOne(t, phoneCard)}}
	server := httptest.NewServer(&carddav.Handler{Backend: backend})
	defer server.Close()
	ctx := context.Background()

	b, err := NewCardDAVBook(ctx, server.URL+"/.well-known/carddav", "alice@example.org", "secret")
	if err != nil {
		t.Fatal(err)
	}
	list, err := b.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Alice Doe" {
		t.Fatalf("List = %+v, %v", list, err)
	}

	saved, err := b.Save(ctx, list[0].WithEdits("Alice D.", list[0].Addresses, ""))
	if err != nil || saved.Name != "Alice D." {
		t.Fatalf("Save = %+v, %v", saved, err)
	}
	if backend.objects[path.Join(book, "abc.vcf")].Value(vcard.FieldTelephone) == "" {
		t.Error("the server's card lost its phone number")
	}

	added, err := b.Save(ctx, New("Bob", []string{"bob@example.net"}, ""))
	if err != nil || added.ID == "" {
		t.Fatalf("Save new = %+v, %v", added, err)
	}
	if list, _ := b.List(ctx); len(list) != 2 {
		t.Fatalf("after add: %d contacts", len(list))
	}
	if err := b.Delete(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := b.List(ctx); len(list) != 1 {
		t.Fatalf("after delete: %d contacts", len(list))
	}
}
