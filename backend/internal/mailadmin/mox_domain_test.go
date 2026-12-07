package mailadmin_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMoxDKIMRotation(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	year := time.Now().Format("2006")
	signing, spare := year+"a", year+"b"

	conf, err := m.DomainConfig(ctx, "example.org")
	must(t, "config", err)
	if want := []mailadmin.MoxDKIMKey{{Selector: signing, Signing: true}, {Selector: spare}}; !reflect.DeepEqual(conf.DKIMKeys, want) {
		t.Errorf("keys = %+v, want %+v", conf.DKIMKeys, want)
	}

	// A rotation: sign with the spare, add a new spare, remove the old key.
	must(t, "sign with the spare", m.DKIMSign(ctx, "example.org", []string{spare}))
	must(t, "add a key", m.DKIMAdd(ctx, "example.org", "next"))
	if !reflect.DeepEqual(fake.DKIMSigning("example.org"), []string{spare}) {
		t.Errorf("signing with %v", fake.DKIMSigning("example.org"))
	}
	records, err := m.DomainRecords(ctx, "example.org")
	must(t, "records", err)
	if !strings.Contains(strings.Join(records, "\n"), "next._domainkey.example.org.") {
		t.Errorf("no record for the new key: %q", records)
	}
	must(t, "remove the old key", m.DKIMRemove(ctx, "example.org", signing))
	conf, err = m.DomainConfig(ctx, "example.org")
	must(t, "config", err)
	if want := []mailadmin.MoxDKIMKey{{Selector: spare, Signing: true}, {Selector: "next"}}; !reflect.DeepEqual(conf.DKIMKeys, want) {
		t.Errorf("keys after rotation = %+v, want %+v", conf.DKIMKeys, want)
	}

	for name, tc := range map[string]struct {
		err  error
		want error
	}{
		"add a selector in use":      {m.DKIMAdd(ctx, "example.org", "next"), mailadmin.ErrAddressTaken},
		"sign with a missing key":    {m.DKIMSign(ctx, "example.org", []string{"gone"}), mailadmin.ErrNotFound},
		"remove a missing key":       {m.DKIMRemove(ctx, "example.org", "gone"), mailadmin.ErrNotFound},
		"config of a missing domain": {func() error { _, err := m.DomainConfig(ctx, "example.com"); return err }(), mailadmin.ErrNotFound},
	} {
		if !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: %v, want %v", name, tc.err, tc.want)
		}
	}
}

func TestMoxReportAddresses(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))

	conf, err := m.DomainConfig(ctx, "example.org")
	must(t, "config", err)
	if conf.DMARCReports == nil || *conf.DMARCReports != (mailadmin.MoxReportAddress{Localpart: "dmarcreports", Account: "postmaster@example.org", Mailbox: "DMARC"}) {
		t.Errorf("dmarc address = %+v", conf.DMARCReports)
	}

	to := mailadmin.MoxReportAddress{Localpart: "reports", Account: "alice@example.org", Mailbox: "Reports"}
	must(t, "set dmarc", m.SetDMARCReportAddress(ctx, "example.org", to))
	must(t, "set tls", m.SetTLSReportAddress(ctx, "example.org", mailadmin.MoxReportAddress{}))
	conf, err = m.DomainConfig(ctx, "example.org")
	must(t, "config", err)
	if conf.DMARCReports == nil || *conf.DMARCReports != to || conf.TLSReports != nil {
		t.Errorf("addresses = %+v, %+v", conf.DMARCReports, conf.TLSReports)
	}

	if err := m.SetDMARCReportAddress(ctx, "example.org", mailadmin.MoxReportAddress{Localpart: "reports", Account: "nobody"}); !isRejectedErr(err) {
		t.Errorf("an account the server lacks: %v", err)
	}
}

func TestMoxReportMailboxes(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	must(t, "another domain", m.DomainAdd(ctx, "example.net", "postmaster@example.org", ""))

	got, err := m.ReportMailboxes(ctx, "postmaster@example.org")
	must(t, "postmaster", err)
	if want := []string{"DMARC", "TLSRPT"}; !reflect.DeepEqual(got, want) {
		t.Errorf("postmaster's report mailboxes = %v, want %v, each once", got, want)
	}
	got, err = m.ReportMailboxes(ctx, "alice@example.org")
	must(t, "alice", err)
	if got == nil || len(got) != 0 {
		t.Errorf("alice receives no reports: %#v, want []", got)
	}

	// Reports of one domain moved to alice are hers alone.
	must(t, "set dmarc", m.SetDMARCReportAddress(ctx, "example.net", mailadmin.MoxReportAddress{Localpart: "reports", Account: "alice@example.org", Mailbox: "Reports/DMARC"}))
	got, err = m.ReportMailboxes(ctx, "alice@example.org")
	must(t, "alice", err)
	if want := []string{"Reports/DMARC"}; !reflect.DeepEqual(got, want) {
		t.Errorf("alice's report mailboxes = %v, want %v", got, want)
	}
}
