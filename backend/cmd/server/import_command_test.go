package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/importer"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestParseImportArgs(t *testing.T) {
	dir := t.TempDir()
	passwords := filepath.Join(dir, "passwords")
	if err := os.WriteFile(passwords, []byte("# moving in\nalice@example.com  alice pass\n\nbob@example.com\tbob-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	req, ok := parseImportArgs([]string{"--domain", "example.com", "--host", "mail.example.org", "--passwords", passwords}, nil, &stderr)
	if !ok {
		t.Fatalf("refused: %s", stderr.String())
	}
	want := map[string]string{"alice@example.com": "alice pass", "bob@example.com": "bob-pass"}
	if req.Login.Kind != importer.KindPerMailbox || !reflect.DeepEqual(req.Login.Passwords, want) || req.Source.Port != 993 || req.Source.TLS != "tls" {
		t.Errorf("request = %+v", req.Source)
	}

	req, ok = parseImportArgs([]string{"--domain", "example.com", "--host", "mail.example.org", "--tls", "starttls", "--port", "143",
		"--master-user", "admin@example.org", "--form", "target%master", "--mailboxes", "alice@example.com, bob@example.com"},
		strings.NewReader("master secret\n"), &stderr)
	if !ok || req.Login.Password != "master secret" || !reflect.DeepEqual(req.Login.Mailboxes, []string{"alice@example.com", "bob@example.com"}) {
		t.Errorf("master: %v %+v", ok, req.Login.Mailboxes)
	}
	if req.Source.Sieve != nil {
		t.Errorf("a ManageSieve server without --sieve-host: %+v", req.Source.Sieve)
	}
	req, ok = parseImportArgs([]string{"--domain", "example.com", "--host", "mail.example.org", "--passwords", passwords,
		"--sieve-host", "sieve.example.org"}, nil, &stderr)
	if !ok || req.Source.Sieve == nil || *req.Source.Sieve != (importer.Endpoint{Host: "sieve.example.org", Port: 4190, TLS: "starttls"}) {
		t.Errorf("--sieve-host: %v %+v", ok, req.Source.Sieve)
	}

	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("alice@example.com secret-one\nbob@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--domain", "example.com"},
		{"--master-user", "admin@example.org", "--passwords", passwords},
		{"--passwords", bad},
		{"--master-user", "admin@example.org", "extra"},
	} {
		stderr.Reset()
		if _, ok := parseImportArgs(args, strings.NewReader(""), &stderr); ok {
			t.Errorf("%q taken", args)
		}
		if strings.Contains(stderr.String(), "secret-one") {
			t.Errorf("%q: a password reached the output: %s", args, stderr.String())
		}
	}
}

// cmdStore is the import's store in memory.
type cmdStore struct {
	folders   map[string][2]uint32
	passwords map[string]string
}

func (s *cmdStore) Folder(_ context.Context, a, f string) (uint32, uint32, bool, error) {
	v, ok := s.folders[a+"/"+f]
	return v[0], v[1], ok, nil
}
func (s *cmdStore) SaveFolder(_ context.Context, a, f string, v, l uint32) error {
	s.folders[a+"/"+f] = [2]uint32{v, l}
	return nil
}
func (s *cmdStore) HeldPassword(context.Context, string) (string, bool, error) { return "", false, nil }
func (s *cmdStore) ImportPassword(_ context.Context, a string) (string, bool, error) {
	p, ok := s.passwords[a]
	return p, ok, nil
}
func (s *cmdStore) SaveImportPassword(_ context.Context, a, p string) error {
	s.passwords[a] = p
	return nil
}
func (s *cmdStore) ContactsCopied(context.Context, string) (bool, error) { return false, nil }
func (s *cmdStore) SaveContacts(context.Context, string, []contacts.Imported) error {
	return nil
}

func hostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return host, n
}

func TestFiltersLine(t *testing.T) {
	two := 2
	for _, tc := range []struct {
		p    importer.MailboxProgress
		want string
	}{
		{importer.MailboxProgress{}, "no filters"},
		{importer.MailboxProgress{Filters: &two}, "2 filters"},
		{importer.MailboxProgress{Filters: &two, FiltersRefused: []string{"moved", "notify"}}, "2 filters (refused: moved, notify)"},
		{importer.MailboxProgress{Error: importer.ErrFiltersFailed}, "filters failed"},
	} {
		if got := filtersLine(tc.p); got != tc.want {
			t.Errorf("filtersLine(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestImportCommand(t *testing.T) {
	body := "Message-Id: <m1@example.org>\r\nSubject: hello\r\n\r\nHello\r\n"
	source := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 3, RealFetch: true,
		Messages: []imaptest.Message{{UID: 1, MessageID: "m1@example.org", Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Body: body}}}}))
	defer source.Close()
	target := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true}}))
	defer target.Close()
	fake := moxtest.New(t)
	mox, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := mox.DomainAdd(context.Background(), "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	targetHost, targetPort := hostPort(t, target.Addr())
	sourceHost, sourcePort := hostPort(t, source.Addr())
	im := &importer.Importer{
		Store: &cmdStore{folders: map[string][2]uint32{}, passwords: map[string]string{}}, Bundled: mox,
		Target: importer.Endpoint{Host: targetHost, Port: targetPort, TLS: "none"},
	}
	req := importer.Request{
		Source: importer.Source{Host: sourceHost, Port: sourcePort, TLS: "none"},
		Login:  importer.Login{Kind: importer.KindPerMailbox, Passwords: map[string]string{"alice@example.com": "alice-secret"}},
		Domain: "example.com",
	}
	var stdout, stderr bytes.Buffer
	if code := importCommand(context.Background(), im, req, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want := "alice@example.com: INBOX: 1 copied, 0 already there\n" +
		"alice@example.com: done: 1 folders, 1 copied, 0 already there, no contacts, no filters, password reset\n" +
		"set these passwords in the admin app: alice@example.com\n"
	if stdout.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", stdout.String(), want)
	}
	if strings.Contains(stdout.String()+stderr.String(), "alice-secret") {
		t.Error("a password reached the output")
	}

	req.Domain = "example.net"
	req.Login.Passwords = map[string]string{"alice@example.net": "alice-secret"}
	stdout.Reset()
	stderr.Reset()
	if code := importCommand(context.Background(), im, req, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "domain") {
		t.Errorf("a domain the bundled server doesn't serve: %d %s", code, stderr.String())
	}
}
