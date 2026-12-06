//go:build integration

package calendar_test

// The link and subscription rules live partly in SQL (ownership, uniqueness, the limits
// under concurrency, deletion with the user), so they are proven against the test stack's
// Postgres with the migrations applied.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func storePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run against a real PostgreSQL database (compose.test.yaml sets it); migrations must already be applied")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("pool.Ping: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// newUser adds a bare Eigenpost user, which is all the calendar tables refer to.
func newUser(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users DEFAULT VALUES RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("add user: %v", err)
	}
	return id
}

func TestCalendarStoreLinks(t *testing.T) {
	pool := storePool(t)
	keys := secretstest.Keyring(t)
	store := calendar.NewStore(pool, keys, auth.CalendarLinkPasswordColumn)
	ctx := context.Background()
	alice, bob := newUser(t, pool), newUser(t, pool)

	link, err := store.AddLink(ctx, alice, calendar.Link{Address: "alice@example.org", URL: "https://cal.example.org/dav/", Username: "alice@example.org"}, "app-password-1")
	if err != nil || link.ID == "" || link.Status != calendar.LinkOK {
		t.Fatalf("add: %+v, %v", link, err)
	}

	// Only the owner sees it.
	if list, err := store.Links(ctx, alice); err != nil || len(list) != 1 || list[0] != link {
		t.Fatalf("alice's links = %+v, %v", list, err)
	}
	if list, err := store.Links(ctx, bob); err != nil || len(list) != 0 {
		t.Fatalf("bob's links = %+v, %v", list, err)
	}
	if _, _, err := store.Link(ctx, bob, link.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob reads alice's link: %v", err)
	}
	if _, _, err := store.Link(ctx, alice, "not-a-uuid"); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("an id that isn't one: %v", err)
	}

	// The password comes back as given, and the column holds it sealed.
	got, password, err := store.Link(ctx, alice, link.ID)
	if err != nil || got != link || password != "app-password-1" {
		t.Fatalf("get: %+v %q, %v", got, password, err)
	}
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT password_encrypted FROM calendar_links WHERE id = $1`, link.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || bytes.Contains(sealed, []byte("app-password-1")) {
		t.Errorf("the column holds the password in the clear: %q", sealed)
	}
	if opened, err := keys.Open(sealed, auth.CalendarLinkPasswordColumn.AD(link.ID)); err != nil || string(opened) != "app-password-1" {
		t.Errorf("the sealed value doesn't open for its row: %q, %v", opened, err)
	}

	// A refused password is marked; a new one clears the mark.
	if err := store.SetLinkStatus(ctx, bob, link.ID, calendar.LinkNeedsPassword); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob marks alice's link: %v", err)
	}
	if err := store.SetLinkStatus(ctx, alice, link.ID, calendar.LinkNeedsPassword); err != nil {
		t.Fatal(err)
	}
	if got, _, err := store.Link(ctx, alice, link.ID); err != nil || got.Status != calendar.LinkNeedsPassword {
		t.Fatalf("after refusal: %+v, %v", got, err)
	}
	if _, err := store.SetLinkPassword(ctx, bob, link.ID, "stolen"); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob sets alice's password: %v", err)
	}
	updated, err := store.SetLinkPassword(ctx, alice, link.ID, "app-password-2")
	if err != nil || updated.Status != calendar.LinkOK {
		t.Fatalf("new password: %+v, %v", updated, err)
	}
	if _, password, err := store.Link(ctx, alice, link.ID); err != nil || password != "app-password-2" {
		t.Fatalf("after the new password: %q, %v", password, err)
	}

	// The same server and user name can't be linked twice by one person; another may.
	if _, err := store.AddLink(ctx, alice, calendar.Link{Address: "alice@example.org", URL: link.URL, Username: link.Username}, "x"); !errors.Is(err, calendar.ErrLinkExists) {
		t.Errorf("linked twice: %v", err)
	}
	if _, err := store.AddLink(ctx, bob, calendar.Link{Address: "alice@example.org", URL: link.URL, Username: link.Username}, "x"); err != nil {
		t.Errorf("another person links the same: %v", err)
	}

	if err := store.DeleteLink(ctx, bob, link.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob deletes alice's link: %v", err)
	}
	if err := store.DeleteLink(ctx, alice, link.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Link(ctx, alice, link.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
	if err := store.DeleteLink(ctx, alice, link.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

// Two adds at once with nine links leave ten: the limit holds under concurrency.
func TestCalendarStoreLinkLimit(t *testing.T) {
	pool := storePool(t)
	store := calendar.NewStore(pool, secretstest.Keyring(t), auth.CalendarLinkPasswordColumn)
	ctx := context.Background()
	user := newUser(t, pool)
	add := func(i int) error {
		_, err := store.AddLink(ctx, user, calendar.Link{Address: "alice@example.org", URL: fmt.Sprintf("https://cal%d.example.org/", i), Username: "alice"}, "pw")
		return err
	}
	for i := 0; i < calendar.MaxLinks-1; i++ {
		if err := add(i); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = add(100 + i)
		}(i)
	}
	wg.Wait()
	ok, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, calendar.ErrTooManyLinks):
			refused++
		default:
			t.Errorf("concurrent add: %v", err)
		}
	}
	if ok != 1 || refused != 1 {
		t.Errorf("%d added, %d refused; want one each", ok, refused)
	}
	if list, err := store.Links(ctx, user); err != nil || len(list) != calendar.MaxLinks {
		t.Errorf("%d links, %v; want %d", len(list), err, calendar.MaxLinks)
	}
}

func TestCalendarStoreSubscriptions(t *testing.T) {
	pool := storePool(t)
	store := calendar.NewStore(pool, secretstest.Keyring(t), auth.CalendarLinkPasswordColumn)
	ctx := context.Background()
	alice, bob := newUser(t, pool), newUser(t, pool)
	red := "red"
	link := fmt.Sprintf("https://example.org/holidays-%d.ics", time.Now().UnixNano())

	sub, err := store.AddSubscription(ctx, alice, calendar.Subscription{URL: link, Name: "Holidays", Color: &red})
	if err != nil || sub.ID == "" || sub.Color == nil || *sub.Color != "red" {
		t.Fatalf("add: %+v, %v", sub, err)
	}
	if list, err := store.Subscriptions(ctx, alice); err != nil || len(list) != 1 || list[0].Name != "Holidays" {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if list, err := store.Subscriptions(ctx, bob); err != nil || len(list) != 0 {
		t.Fatalf("bob's list: %+v, %v", list, err)
	}
	if _, err := store.Subscription(ctx, bob, sub.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob reads alice's subscription: %v", err)
	}
	if _, err := store.AddSubscription(ctx, alice, calendar.Subscription{URL: link, Name: "Again"}); !errors.Is(err, calendar.ErrSubscriptionExists) {
		t.Errorf("subscribed twice: %v", err)
	}

	// A rename keeps the colour; a null colour removes it and keeps the name.
	name := "Public holidays"
	if got, err := store.UpdateSubscription(ctx, alice, sub.ID, &name, nil, false); err != nil || got.Name != name || got.Color == nil || *got.Color != "red" {
		t.Fatalf("rename: %+v, %v", got, err)
	}
	if got, err := store.UpdateSubscription(ctx, alice, sub.ID, nil, nil, true); err != nil || got.Name != name || got.Color != nil {
		t.Fatalf("recolour: %+v, %v", got, err)
	}
	if _, err := store.UpdateSubscription(ctx, bob, sub.ID, &name, nil, false); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("bob renames alice's subscription: %v", err)
	}

	// Removing tells whether anyone else still names the link.
	other, err := store.AddSubscription(ctx, bob, calendar.Subscription{URL: link, Name: "Holidays"})
	if err != nil {
		t.Fatal(err)
	}
	if got, still, err := store.DeleteSubscription(ctx, alice, sub.ID); err != nil || got != link || !still {
		t.Fatalf("delete with bob still subscribed: %q %v, %v", got, still, err)
	}
	if _, still, err := store.DeleteSubscription(ctx, bob, other.ID); err != nil || still {
		t.Fatalf("delete of the last: %v, %v", still, err)
	}
	if _, _, err := store.DeleteSubscription(ctx, bob, other.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}

	// At most twenty per person.
	for i := 0; i < calendar.MaxSubscriptions; i++ {
		if _, err := store.AddSubscription(ctx, alice, calendar.Subscription{URL: fmt.Sprintf("%s?n=%d", link, i), Name: "N"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.AddSubscription(ctx, alice, calendar.Subscription{URL: link + "?n=extra", Name: "N"}); !errors.Is(err, calendar.ErrTooManySubscriptions) {
		t.Errorf("a twenty-first: %v", err)
	}
}

// A user's links and subscriptions go with them.
func TestCalendarStoreUserDeleted(t *testing.T) {
	pool := storePool(t)
	store := calendar.NewStore(pool, secretstest.Keyring(t), auth.CalendarLinkPasswordColumn)
	ctx := context.Background()
	user := newUser(t, pool)
	if _, err := store.AddLink(ctx, user, calendar.Link{Address: "alice@example.org", URL: "https://cal.example.org/", Username: "alice"}, "pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddSubscription(ctx, user, calendar.Subscription{URL: "https://example.org/h.ics", Name: "Holidays"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM calendar_links WHERE user_id = $1) + (SELECT count(*) FROM calendar_subscriptions WHERE user_id = $1)`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d rows left after the user was deleted", n)
	}
}
