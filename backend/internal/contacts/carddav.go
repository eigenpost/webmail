package contacts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
)

// ErrUnavailable reports a mail server whose address book couldn't be reached.
var ErrUnavailable = errors.New("contacts: the mail server's address book can't be reached")

// CardDAVBook is a person's address book on their mail server.
type CardDAVBook struct {
	client *carddav.Client
	book   string
}

// bookPaths remembers where each person's address book is, so finding it costs one lookup.
var bookPaths sync.Map

// NewCardDAVBook opens username's first address book at url. It follows a redirect only on the same
// server, so the password never goes anywhere else; servers send /.well-known/carddav on that way.
func NewCardDAVBook(ctx context.Context, url, username, password string) (*CardDAVBook, error) {
	httpClient := webdav.HTTPClientWithBasicAuth(&http.Client{Timeout: 20 * time.Second, CheckRedirect: sameServer}, username, password)
	client, err := carddav.NewClient(httpClient, url)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	key := url + "\x00" + username
	if book, ok := bookPaths.Load(key); ok {
		return &CardDAVBook{client: client, book: book.(string)}, nil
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
	if len(books) == 0 {
		return nil, fmt.Errorf("%w: no address book", ErrUnavailable)
	}
	bookPaths.Store(key, books[0].Path)
	return &CardDAVBook{client: client, book: books[0].Path}, nil
}

func sameServer(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// List implements Book.
func (b *CardDAVBook) List(ctx context.Context) ([]Contact, error) {
	objects, err := b.client.QueryAddressBook(ctx, b.book, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	list := []Contact{}
	for _, object := range objects {
		c, ok := FromCard(object.Card)
		if !ok {
			continue
		}
		if c.ID == "" {
			c.ID = strings.TrimSuffix(path.Base(object.Path), ".vcf")
		}
		c.href = object.Path
		list = append(list, c)
	}
	Sort(list)
	return list, nil
}

// Save implements Book.
func (b *CardDAVBook) Save(ctx context.Context, c Contact) (Contact, error) {
	c = c.withID()
	href := c.href
	if href == "" {
		href = path.Join(b.book, c.ID+".vcf")
	}
	card := c.Card()
	object, err := b.client.PutAddressObject(ctx, href, card, nil)
	if err != nil {
		return Contact{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// The server answers with where it put the card, not the card itself.
	saved, _ := FromCard(card)
	saved.href = object.Path
	return saved, nil
}

// Delete implements Book.
func (b *CardDAVBook) Delete(ctx context.Context, id string) error {
	list, err := b.List(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.ID == id {
			if err := b.client.RemoveAll(ctx, c.href, nil); err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			return nil
		}
	}
	return nil
}
