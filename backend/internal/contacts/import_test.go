package contacts

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/carddav"
)

// bookServer is a CardDAV server holding one address book with cards.
type bookServer struct {
	cards []carddav.AddressObject
}

const bookPath = "/alice/contacts/default/"

func (b *bookServer) CurrentUserPrincipal(context.Context) (string, error) { return "/alice/", nil }
func (b *bookServer) AddressBookHomeSetPath(context.Context) (string, error) {
	return "/alice/contacts/", nil
}
func (b *bookServer) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	return []carddav.AddressBook{{Path: bookPath, Name: "Contacts"}}, nil
}
func (b *bookServer) GetAddressBook(_ context.Context, path string) (*carddav.AddressBook, error) {
	return &carddav.AddressBook{Path: bookPath, Name: "Contacts"}, nil
}
func (b *bookServer) CreateAddressBook(context.Context, *carddav.AddressBook) error { return nil }
func (b *bookServer) DeleteAddressBook(context.Context, string) error               { return nil }
func (b *bookServer) GetAddressObject(_ context.Context, path string, _ *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	for _, c := range b.cards {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, http.ErrMissingFile
}
func (b *bookServer) ListAddressObjects(context.Context, string, *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	return b.cards, nil
}
func (b *bookServer) QueryAddressObjects(context.Context, string, *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	return b.cards, nil
}
func (b *bookServer) PutAddressObject(context.Context, string, vcard.Card, *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	return nil, http.ErrNotSupported
}
func (b *bookServer) DeleteAddressObject(context.Context, string) error { return nil }

// versionLine is a card's VERSION line inside a CardDAV answer, whose XML
// writes the line ending as character references.
var versionLine = regexp.MustCompile(`VERSION:3\.0(&#xD;&#xA;|\r?\n)`)

// withoutVersion serves h's answers with every card's VERSION line taken
// out, as some servers send them, counting the lines removed in stripped.
func withoutVersion(h http.Handler, stripped *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			if k != "Content-Length" {
				w.Header()[k] = v
			}
		}
		w.WriteHeader(rec.Code)
		stripped.Add(int32(len(versionLine.FindAll(rec.Body.Bytes(), -1))))
		if _, err := w.Write(versionLine.ReplaceAll(rec.Body.Bytes(), nil)); err != nil {
			panic(err)
		}
	})
}

// A card a server sends without VERSION is read, and stored as version 3.0
// rather than failing the import.
func TestReadAllCardDAV_CardWithoutVersion(t *testing.T) {
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, "carol-1")
	card.SetValue(vcard.FieldFormattedName, "Carol")
	card.SetValue(vcard.FieldEmail, "carol@example.net")
	backend := &bookServer{cards: []carddav.AddressObject{{Path: bookPath + "carol-1.vcf", Card: card}}}
	var stripped atomic.Int32
	srv := httptest.NewServer(withoutVersion(&carddav.Handler{Backend: backend}, &stripped))
	defer srv.Close()

	cards, err := ReadAllCardDAV(context.Background(), srv.URL+"/", "alice@example.com", "alice-pass", 10)
	if err != nil {
		t.Fatal(err)
	}
	if stripped.Load() == 0 {
		t.Fatal("the server sent no card without VERSION")
	}
	if len(cards) != 1 || cards[0].ID != "carol-1" {
		t.Fatalf("cards = %+v", cards)
	}
	if got := cards[0].Card.Value(vcard.FieldVersion); got != "3.0" {
		t.Errorf("VERSION = %q", got)
	}
	var raw bytes.Buffer
	if err := vcard.NewEncoder(&raw).Encode(Normalized(cards[0].Card)); err != nil {
		t.Fatalf("the card can't be stored: %v", err)
	}
	if !strings.Contains(raw.String(), "carol@example.net") {
		t.Errorf("stored card = %q", raw.String())
	}
}

func TestNormalized(t *testing.T) {
	bare := vcard.Card{}
	bare.SetValue(vcard.FieldEmail, "carol@example.net")
	got := Normalized(bare)
	if got.Value(vcard.FieldVersion) != "3.0" || bare.Value(vcard.FieldVersion) != "" {
		t.Errorf("normalised %q, original %q", got.Value(vcard.FieldVersion), bare.Value(vcard.FieldVersion))
	}
	four := vcard.Card{}
	four.SetValue(vcard.FieldVersion, "4.0")
	if Normalized(four).Value(vcard.FieldVersion) != "4.0" {
		t.Error("a card's own version was replaced")
	}
}
