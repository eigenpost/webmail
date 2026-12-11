//go:build integration

package mailadmin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// moxMailbox is a domain of the test's own on the real mox with its
// postmaster's mailbox, which can sign in; both go when the test ends.
type moxMailbox struct {
	domain, account, address, password string
}

func newMoxMailbox(t *testing.T, m *mailadmin.Mox) moxMailbox {
	t.Helper()
	ctx := context.Background()
	mb := moxMailbox{domain: moxtest.Unique("f") + ".example.org", account: moxtest.Unique("postmaster"), password: "Postmaster-password-1"}
	mb.address = "postmaster@" + mb.domain
	must(t, "add domain", m.DomainAdd(ctx, mb.domain, mb.account, "postmaster"))
	// A new domain requires a second factor, which these tests aren't about:
	// the password signs in only where the domain leaves it optional.
	must(t, "second factor optional", m.SetDomainSecondFactor(ctx, mb.domain, false))
	t.Cleanup(func() {
		// mox removes a domain only once no address in it remains, and the
		// account that receives its reports only after the domain.
		// A message the test sent may still wait in mox's queue for delivery, and
		// mox keeps an address with queued mail: wait for it to be delivered.
		err := m.AddressRemove(ctx, mb.address)
		for deadline := time.Now().Add(time.Minute); err != nil && strings.Contains(err.Error(), "queue contains message") && time.Now().Before(deadline); {
			time.Sleep(time.Second)
			err = m.AddressRemove(ctx, mb.address)
		}
		if err != nil {
			t.Errorf("remove address: %v", err)
		}
		if err := m.DomainRemove(ctx, mb.domain); err != nil {
			t.Errorf("remove domain: %v", err)
		}
		if err := m.AccountRemove(ctx, mb.account); err != nil {
			t.Errorf("remove account: %v", err)
		}
	})
	must(t, "set password", m.SetPassword(ctx, mb.account, mb.password))
	return mb
}

func realMox(t *testing.T) (*moxtest.Mox, *mailadmin.Mox) {
	t.Helper()
	server := moxtest.Real(t)
	m, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	return server, m
}

// A hold rule on the recipient's domain holds the next message submitted to
// it in the queue, and removing the rule leaves it held, as mox documents.
func TestMoxHoldRule_Real(t *testing.T) {
	server, m := realMox(t)
	ctx := context.Background()
	mb := newMoxMailbox(t, m)
	recipientDomain := moxtest.Unique("held") + ".example.net"
	recipient := "carol@" + recipientDomain

	rule, err := m.HoldRuleAdd(ctx, mailadmin.MoxHoldRule{RecipientDomain: recipientDomain})
	must(t, "add hold rule", err)
	removed := false
	t.Cleanup(func() {
		if removed {
			return
		}
		if err := m.HoldRuleRemove(context.Background(), rule.ID); err != nil {
			t.Errorf("remove hold rule: %v", err)
		}
	})
	if rule.ID == 0 || rule.RecipientDomain != recipientDomain || rule.Account != "" || rule.SenderDomain != "" {
		t.Errorf("saved rule = %+v", rule)
	}
	rules, err := m.HoldRules(ctx)
	must(t, "hold rules", err)
	if !slices.Contains(rules, rule) {
		t.Errorf("%+v not among %+v", rule, rules)
	}

	submit(t, server, mb.address, mb.password, recipient, "Held by a rule")
	queued := queuedTo(t, m, recipient)
	if queued == nil {
		t.Fatalf("nothing to %s in the queue", recipient)
	}
	t.Cleanup(func() {
		if err := m.QueueDrop(context.Background(), queued.ID); err != nil {
			t.Errorf("drop queued message: %v", err)
		}
	})
	if !queued.Held || queued.From != mb.address || queued.Subject != "Held by a rule" || queued.Attempts != 0 {
		t.Errorf("queued = %+v, want held before any attempt", queued)
	}

	must(t, "remove hold rule", m.HoldRuleRemove(ctx, rule.ID))
	removed = true
	if err := m.HoldRuleRemove(ctx, rule.ID); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("hold rule removed twice: %v", err)
	}
	rules, err = m.HoldRules(ctx)
	must(t, "hold rules", err)
	if slices.ContainsFunc(rules, func(r mailadmin.MoxHoldRule) bool { return r.ID == rule.ID }) {
		t.Errorf("removed rule still listed: %+v", rules)
	}
	if q := queuedTo(t, m, recipient); q == nil || !q.Held {
		t.Errorf("after the rule went: %+v, want still held", q)
	}
}

// queuedTo is the queued message to recipient, nil when there is none.
func queuedTo(t *testing.T, m *mailadmin.Mox, recipient string) *mailadmin.MoxQueued {
	t.Helper()
	queue, err := m.Queue(context.Background())
	must(t, "queue", err)
	for _, q := range queue {
		if q.To == recipient {
			return &q
		}
	}
	return nil
}

// submit sends one message through mox's submission port, signed in as from.
func submit(t *testing.T, server *moxtest.Mox, from, password, to, subject string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := server.DialSubmission(ctx)
	if err != nil {
		t.Fatalf("dial submission: %v", err)
	}
	defer func() {
		// QUIT has already closed it on the way out of a normal submission.
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close submission: %v", err)
		}
	}()
	if err := c.Hello("tests.example.com"); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := c.Auth(sasl.NewPlainClient("", from, password)); err != nil {
		t.Fatalf("auth: %v", err)
	}
	message := fmt.Sprintf("From: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMessage-ID: <%s@example.org>\r\nDate: %s\r\n\r\nHello.\r\n",
		from, to, subject, moxtest.Unique("held"), time.Now().UTC().Format(time.RFC1123Z))
	if err := c.SendMail(from, []string{to}, strings.NewReader(message)); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := c.Quit(); err != nil {
		t.Fatalf("quit: %v", err)
	}
}

// The steps of a DKIM rotation on a real mox: the spare starts signing, a new
// spare is made that doesn't, its DNS record is listed for publishing, and the
// old key is removed once retired.
func TestMoxDKIMRotate_Real(t *testing.T) {
	_, m := realMox(t)
	ctx := context.Background()
	mb := newMoxMailbox(t, m)

	conf, err := m.DomainConfig(ctx, mb.domain)
	must(t, "domain config", err)
	var signing, spares []string
	for _, k := range conf.DKIMKeys {
		if k.Signing {
			signing = append(signing, k.Selector)
		} else {
			spares = append(spares, k.Selector)
		}
	}
	// mox makes a new domain with one key signing and one spare.
	if len(signing) != 1 || len(spares) != 1 {
		t.Fatalf("a new domain's keys = %+v", conf.DKIMKeys)
	}
	old, spare := signing[0], spares[0]

	must(t, "sign with the spare", m.DKIMSign(ctx, mb.domain, []string{spare}))
	next := moxtest.Unique("s")
	must(t, "add a new spare", m.DKIMAdd(ctx, mb.domain, next))
	if err := m.DKIMAdd(ctx, mb.domain, next); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("selector added twice: %v", err)
	}
	if err := m.DKIMSign(ctx, mb.domain, []string{"unknown"}); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("signing with an unknown key: %v", err)
	}
	keys := dkimKeys(t, m, mb.domain)
	want := map[string]bool{old: false, spare: true, next: false}
	if len(keys) != len(want) {
		t.Errorf("keys after rotating = %v, want %v", keys, want)
	}
	for selector, signs := range want {
		if got, ok := keys[selector]; !ok || got != signs {
			t.Errorf("key %s: present %v, signing %v; want signing %v", selector, ok, got, signs)
		}
	}
	records, err := m.DomainRecords(ctx, mb.domain)
	must(t, "records", err)
	if !slices.ContainsFunc(records, func(r string) bool { return strings.HasPrefix(strings.ToLower(r), next+"._domainkey.") }) {
		t.Errorf("no DNS record for the new spare %s among %v", next, records)
	}

	// A week later the retired key goes.
	must(t, "remove the retired key", m.DKIMRemove(ctx, mb.domain, old))
	if err := m.DKIMRemove(ctx, mb.domain, old); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("key removed twice: %v", err)
	}
	keys = dkimKeys(t, m, mb.domain)
	if len(keys) != 2 || !keys[spare] || keys[next] {
		t.Errorf("keys after removing %s = %v", old, keys)
	}
	if _, err := m.DomainConfig(ctx, "unknown.example.com"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("config of an unknown domain: %v", err)
	}
}

// dkimKeys is the domain's keys by selector, true for those that sign.
func dkimKeys(t *testing.T, m *mailadmin.Mox, domain string) map[string]bool {
	t.Helper()
	conf, err := m.DomainConfig(context.Background(), domain)
	must(t, "domain config", err)
	out := make(map[string]bool, len(conf.DKIMKeys))
	for _, k := range conf.DKIMKeys {
		out[k.Selector] = k.Signing
	}
	return out
}

// What Eigenpost keeps of DKIM keys in Postgres, since mox keeps no dates: saved
// and replaced, the keys due for removal, and forgotten one or all at once.
func TestPostgresDKIM_Integration(t *testing.T) {
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run against a real PostgreSQL (backend/compose.test.yaml)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := &mailadmin.PostgresDKIM{Pool: pool}
	domain := moxtest.Unique("dkim") + ".example.org"
	t.Cleanup(func() {
		if err := store.DeleteDKIMKeyDates(context.Background(), mailadmin.DKIMKeyRef{Domain: domain}); err != nil {
			t.Errorf("forget the domain's keys: %v", err)
		}
	})

	now := time.Now().UTC().Truncate(time.Microsecond)
	ref := func(selector string) mailadmin.DKIMKeyRef {
		return mailadmin.DKIMKeyRef{Domain: domain, Selector: selector}
	}
	must(t, "save a", store.SaveDKIMKeyDates(ctx, ref("a"), mailadmin.DKIMKeyDates{Added: now.Add(-30 * 24 * time.Hour)}))
	must(t, "save b", store.SaveDKIMKeyDates(ctx, ref("b"), mailadmin.DKIMKeyDates{Added: now.Add(-time.Hour), RemoveAt: now.Add(7 * 24 * time.Hour)}))
	must(t, "save c", store.SaveDKIMKeyDates(ctx, ref("c"), mailadmin.DKIMKeyDates{Added: now}))
	// Retiring a replaces its dates.
	must(t, "retire a", store.SaveDKIMKeyDates(ctx, ref("a"), mailadmin.DKIMKeyDates{Added: now.Add(-30 * 24 * time.Hour), RemoveAt: now.Add(-time.Minute)}))

	dates, err := store.DKIMKeyDates(ctx, domain)
	must(t, "dates", err)
	if len(dates) != 3 || !dates["a"].RemoveAt.Equal(now.Add(-time.Minute)) || !dates["b"].Added.Equal(now.Add(-time.Hour)) ||
		!dates["c"].Added.Equal(now) || !dates["c"].RemoveAt.IsZero() {
		t.Errorf("dates = %+v", dates)
	}
	if other, err := store.DKIMKeyDates(ctx, "unknown.example.com"); err != nil || len(other) != 0 {
		t.Errorf("another domain's dates = %+v, %v", other, err)
	}

	due := dueFor(t, store, domain, now)
	if !slices.Equal(due, []string{"a"}) {
		t.Errorf("due now = %v, want [a]", due)
	}
	if due := dueFor(t, store, domain, now.Add(8*24*time.Hour)); !slices.Equal(due, []string{"a", "b"}) {
		t.Errorf("due in eight days = %v, want [a b]", due)
	}

	must(t, "forget a", store.DeleteDKIMKeyDates(ctx, ref("a")))
	if due := dueFor(t, store, domain, now); len(due) != 0 {
		t.Errorf("due after forgetting a = %v", due)
	}
	must(t, "forget the domain", store.DeleteDKIMKeyDates(ctx, mailadmin.DKIMKeyRef{Domain: domain}))
	if dates, err := store.DKIMKeyDates(ctx, domain); err != nil || len(dates) != 0 {
		t.Errorf("after forgetting the domain: %+v, %v", dates, err)
	}
}

// dueFor is the selectors of domain due for removal at now, oldest first:
// other tests' domains may be in the table too.
func dueFor(t *testing.T, store *mailadmin.PostgresDKIM, domain string, now time.Time) []string {
	t.Helper()
	due, err := store.DueDKIMRemovals(context.Background(), now)
	must(t, "due", err)
	var out []string
	for _, k := range due {
		if k.Domain == domain {
			out = append(out, k.Selector)
		}
	}
	return out
}

// An account's junk settings round-trip through what the admin reads, and its
// suppression list lists and removes an address its owner suppressed.
func TestMoxJunkSettings_Real(t *testing.T) {
	server, m := realMox(t)
	ctx := context.Background()
	mb := newMoxMailbox(t, m)

	before, err := m.Account(ctx, mb.account)
	must(t, "account", err)
	// mox makes every account with Rejects and its junk filter on; the
	// mailboxes Eigenpost makes keep no copies of refused mail.
	if before.RejectsMailbox != "" || before.KeepRejects || before.JunkThreshold == 0 {
		t.Errorf("a new account = %+v", before)
	}
	must(t, "keep refused", m.SetKeepRefused(ctx, mb.account, true))
	before, err = m.Account(ctx, mb.account)
	must(t, "account", err)
	if before.RejectsMailbox != mailadmin.RefusedMailbox {
		t.Errorf("copies on = %+v", before)
	}

	must(t, "junk threshold", m.SetJunkThreshold(ctx, mb.account, 0.8))
	must(t, "keep rejects", m.SetKeepRejects(ctx, mb.account, true))
	must(t, "keep retired", m.SetKeepRetiredMessages(ctx, mb.account, 48*time.Hour))
	a, err := m.Account(ctx, mb.account)
	must(t, "account", err)
	if a.JunkThreshold != 0.8 || !a.KeepRejects || a.RejectsMailbox != before.RejectsMailbox || a.KeepRetiredMessages != 48*time.Hour {
		t.Errorf("after the changes = %+v", a)
	}

	must(t, "junk filter off", m.SetJunkThreshold(ctx, mb.account, 0))
	must(t, "rejects removed again", m.SetKeepRejects(ctx, mb.account, false))
	must(t, "no retired record", m.SetKeepRetiredMessages(ctx, mb.account, 0))
	a, err = m.Account(ctx, mb.account)
	must(t, "account", err)
	if a.JunkThreshold != 0 || a.KeepRejects || a.RejectsMailbox != before.RejectsMailbox || a.KeepRetiredMessages != 0 {
		t.Errorf("after turning them off = %+v", a)
	}
	must(t, "no copies", m.SetKeepRefused(ctx, mb.account, false))
	if a, err := m.Account(ctx, mb.account); err != nil || a.RejectsMailbox != "" || a.KeepRejects {
		t.Errorf("copies off = %+v, %v", a, err)
	}
	// Turned on again, the filter gets mox's settings for a new account.
	must(t, "junk filter on", m.SetJunkThreshold(ctx, mb.account, 0.9))
	if a, err := m.Account(ctx, mb.account); err != nil || a.JunkThreshold != 0.9 {
		t.Errorf("filter on again = %+v, %v", a, err)
	}

	unknown := moxtest.Unique("nobody")
	if err := m.SetKeepRejects(ctx, unknown, true); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("keep rejects of an unknown account: %v", err)
	}
	if _, err := m.Suppressions(ctx, unknown); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("suppressions of an unknown account: %v", err)
	}

	// Bounces and complaints suppress addresses on their own; the account's
	// owner can add one through mox's web API, which is what is real here.
	suppressed := "Dave@" + moxtest.Unique("gone") + ".example.net"
	suppress(t, server, mb.address, mb.password, suppressed, "tests\nsecond line")
	list, err := m.Suppressions(ctx, mb.account)
	must(t, "suppressions", err)
	if len(list) != 1 || !strings.EqualFold(list[0].Address, suppressed) || list[0].Reason != "tests" || !list[0].Manual || list[0].At.IsZero() {
		t.Errorf("suppressions = %+v", list)
	}
	must(t, "remove suppression", m.SuppressionRemove(ctx, mb.account, suppressed))
	must(t, "remove it again", m.SuppressionRemove(ctx, mb.account, suppressed))
	if list, err := m.Suppressions(ctx, mb.account); err != nil || len(list) != 0 {
		t.Errorf("after removing: %+v, %v", list, err)
	}
}

// suppress adds address to the account's suppression list through mox's web
// API, signed in as the account's own address.
func suppress(t *testing.T, server *moxtest.Mox, account, password, address, reason string) {
	t.Helper()
	request, err := json.Marshal(map[string]any{"EmailAddress": address, "Manual": true, "Reason": reason})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	endpoint := server.URL("/webapi/v0/SuppressionAdd")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(url.Values{"request": {string(request)}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(account, password)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("suppress: %v", err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Errorf("suppress: close: %v", err)
		}
	}()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("suppress = %d %s", res.StatusCode, body)
	}
}
