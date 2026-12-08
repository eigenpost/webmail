package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// runCmd runs the config command against path and returns the exit code and
// both outputs.
func runCmd(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunCommand(append([]string{"--file", path}, args...), &out, &errOut, "")
	return code, out.String(), errOut.String()
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "eigenpost.yaml")
	if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustLoad(t *testing.T, path string) *Config {
	t.Helper()
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load after edit: %v\n%s", err, readFile(t, path))
	}
	return c
}

const commented = `# Operator configuration.
# Second header line.

# Who may sign in.
signin:
  allow: ["example.com"] # the main domain
  block: ["bob@example.com"]

# Mail servers.
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`

func TestEditKeepsCommentsAndOrder(t *testing.T) {
	p := writeConfig(t, commented)
	code, out, errOut := runCmd(t, p, "domain-add", "Example.ORG")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if want := "Added example.org to signin.allow.\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	got := readFile(t, p)
	want := strings.Replace(commented, `allow: ["example.com"]`, `allow: ["example.com", "example.org"]`, 1)
	if got != want {
		t.Errorf("file after edit:\n%s\nwant:\n%s", got, want)
	}
	if a := mustLoad(t, p).SignIn().Allow(); !reflect.DeepEqual(a, []string{"example.com", "example.org"}) {
		t.Errorf("signin.allow = %q", a)
	}
}

func TestEditKeepsModeAndLeavesNoTempFiles(t *testing.T) {
	p := writeConfig(t, commented)
	if code, _, errOut := runCmd(t, p, "block", "addAccount", "biz.example"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %q, want only the config file", names)
	}
	if b := mustLoad(t, p).AddAccount().Block(); !reflect.DeepEqual(b, []string{"biz.example"}) {
		t.Errorf("addAccount.block = %q", b)
	}
}

func TestEditDuplicateIsNoOp(t *testing.T) {
	p := writeConfig(t, commented)
	for _, args := range [][]string{
		{"domain-add", "example.com"},
		{"domain-add", " EXAMPLE.com "},
		{"block", "signin", "Bob@Example.com"},
	} {
		code, out, _ := runCmd(t, p, args...)
		if code != 0 {
			t.Errorf("%q: code %d, want 0", args, code)
		}
		if !strings.Contains(out, "is already in") {
			t.Errorf("%q: stdout %q, want an already-listed message", args, out)
		}
		if got := readFile(t, p); got != commented {
			t.Errorf("%q changed the file:\n%s", args, got)
		}
	}
}

func TestEditInvalidRefusedFileUnchanged(t *testing.T) {
	p := writeConfig(t, commented)
	for _, args := range [][]string{
		{"domain-add", "@example.com"},
		{"domain-add", "alice@example.com"},
		{"allow", "signin", "alice@@example.com"},
		{"allow", "signin", "not valid"},
		{"allow", "nolist", "example.com"},
		{"domain-add"},
		{"frobnicate"},
	} {
		code, out, errOut := runCmd(t, p, args...)
		if code == 0 {
			t.Errorf("%q: exit 0, want an error (stdout %q)", args, out)
		}
		if errOut == "" {
			t.Errorf("%q: no error message", args)
		}
		if got := readFile(t, p); got != commented {
			t.Errorf("%q changed the file", args)
		}
	}
}

func TestEditInvalidFileRefused(t *testing.T) {
	bad := "signin:\n  allow: [example.com]\nsurprise: true\n"
	p := writeConfig(t, bad)
	code, _, errOut := runCmd(t, p, "domain-add", "example.org")
	if code == 0 || !strings.Contains(errOut, "surprise") {
		t.Errorf("code %d, stderr %q; want the validation error", code, errOut)
	}
	if got := readFile(t, p); got != bad {
		t.Errorf("file changed:\n%s", got)
	}

	// A list key holding the wrong kind of value is refused too.
	scalar := "signin: open\n"
	p = writeConfig(t, scalar)
	if code, _, _ := runCmd(t, p, "domain-add", "example.org"); code == 0 {
		t.Error("signin: <scalar> accepted")
	}
	if got := readFile(t, p); got != scalar {
		t.Errorf("file changed:\n%s", got)
	}
}

func TestEditLimitedToMessage(t *testing.T) {
	p := writeConfig(t, "# Open for now.\nsignin:\n  allow: []\n")
	code, out, errOut := runCmd(t, p, "domain-add", "example.com")
	if code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	want := "Added example.com to signin.allow.\nSign-in is now limited to: example.com\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	// Already limited: no message the second time.
	_, out, _ = runCmd(t, p, "allow", "signin", "alice@example.org")
	if strings.Contains(out, "limited") {
		t.Errorf("second add printed %q", out)
	}
	// Emptying the allow list says sign-in is open again.
	runCmd(t, p, "domain-remove", "example.com")
	_, out, _ = runCmd(t, p, "unlist", "signin", "alice@example.org")
	if !strings.Contains(out, "Sign-in is now open to any address.") {
		t.Errorf("emptying signin.allow printed %q", out)
	}
	if !strings.HasPrefix(readFile(t, p), "# Open for now.\n") {
		t.Errorf("header comment lost:\n%s", readFile(t, p))
	}
}

func TestEditUnlistRemovesFromBoth(t *testing.T) {
	p := writeConfig(t, "addAccount:\n  allow: [example.com, example.org]\n  block: [Example.com, example.net]\n")
	code, out, errOut := runCmd(t, p, "unlist", "addAccount", "example.com")
	if code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if want := "Removed example.com from addAccount.allow and addAccount.block.\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	c := mustLoad(t, p)
	if a, b := c.AddAccount().Allow(), c.AddAccount().Block(); !reflect.DeepEqual(a, []string{"example.org"}) || !reflect.DeepEqual(b, []string{"example.net"}) {
		t.Errorf("after unlist allow %q block %q", a, b)
	}
}

func TestEditRemoveMissingFails(t *testing.T) {
	p := writeConfig(t, commented)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"domain-remove", "example.org"}, "example.org is not in signin.allow.\n"},
		{[]string{"unlist", "signin", "alice@example.org"}, "alice@example.org is not in signin.allow or signin.block.\n"},
		{[]string{"unlist", "addAccount", "example.org"}, "example.org is not in addAccount.allow or addAccount.block.\n"},
	} {
		code, out, _ := runCmd(t, p, tt.args...)
		if code == 0 {
			t.Errorf("%q: exit 0, want non-zero", tt.args)
		}
		if out != tt.want {
			t.Errorf("%q: stdout %q, want %q", tt.args, out, tt.want)
		}
		if got := readFile(t, p); got != commented {
			t.Errorf("%q changed the file", tt.args)
		}
	}
}

func TestEditCreatesMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "eigenpost.yaml")
	code, out, errOut := runCmd(t, p, "domain-add", "example.com")
	if code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	want := "Created " + p + ".\nAdded example.com to signin.allow.\nSign-in is now limited to: example.com\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if got, want := readFile(t, p), "signin:\n  allow:\n    - example.com\n"; got != want {
		t.Errorf("created file %q, want %q", got, want)
	}

	// Removing from a file that doesn't exist creates nothing.
	missing := filepath.Join(t.TempDir(), "none.yaml")
	if code, _, _ := runCmd(t, missing, "domain-remove", "example.com"); code == 0 {
		t.Error("domain-remove on a missing file exited 0")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("domain-remove created the file: %v", err)
	}
}

func TestEditCommentOnlyFile(t *testing.T) {
	p := writeConfig(t, "# Nothing configured yet.\n")
	if code, _, errOut := runCmd(t, p, "block", "signin", "bob@example.com"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if got, want := readFile(t, p), "# Nothing configured yet.\n\nsignin:\n  block:\n    - bob@example.com\n"; got != want {
		t.Errorf("file %q, want %q", got, want)
	}
}

func TestEditNullListValues(t *testing.T) {
	p := writeConfig(t, "signin:\naddAccount:\n  allow:\n")
	if code, _, errOut := runCmd(t, p, "allow", "addaccount", "*"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if code, _, errOut := runCmd(t, p, "domain-add", "*.example.net"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	c := mustLoad(t, p)
	if a := c.AddAccount().Allow(); !reflect.DeepEqual(a, []string{"*"}) {
		t.Errorf("addAccount.allow = %q", a)
	}
	if a := c.SignIn().Allow(); !reflect.DeepEqual(a, []string{"*.example.net"}) {
		t.Errorf("signin.allow = %q", a)
	}
}

func TestEditThroughSymlinkKeepsLink(t *testing.T) {
	real := writeConfig(t, commented)
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if code, _, errOut := runCmd(t, link, "domain-add", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if !strings.Contains(readFile(t, real), "example.org") {
		t.Error("the link's target was not edited")
	}
}

func TestShow(t *testing.T) {
	p := writeConfig(t, commented)
	code, out, errOut := runCmd(t, p, "show")
	if code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	want := "File: " + p + `

signin:
  allow: example.com
  block: bob@example.com

addAccount:
  allow: (empty: any mailbox)
  block: (empty)

servers:
  example.com
default: none
turnstile: none
`
	if out != want {
		t.Errorf("show:\n%s\nwant:\n%s", out, want)
	}

	if code, _, errOut := runCmd(t, filepath.Join(t.TempDir(), "none.yaml"), "show"); code == 0 || errOut == "" {
		t.Error("show on a missing file succeeded")
	}
}

func TestCommandNeedsAFile(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := RunCommand([]string{"show"}, &out, &errOut, ""); code != exitUsage {
		t.Errorf("code %d, want %d", code, exitUsage)
	}
	if !strings.Contains(errOut.String(), "EIGENPOST_CONFIG") {
		t.Errorf("stderr %q", errOut.String())
	}
	// EIGENPOST_CONFIG is used without --file.
	p := writeConfig(t, commented)
	out.Reset()
	if code := RunCommand([]string{"show"}, &out, &errOut, p); code != 0 || !strings.Contains(out.String(), "bob@example.com") {
		t.Errorf("code %d, stdout %q", code, out.String())
	}
}

// chownCall is one call to the chown seam.
type chownCall struct {
	name     string
	uid, gid int
}

// fakeOwnerSeams replaces geteuid and chown for one test. chown records its
// calls and returns err.
func fakeOwnerSeams(t *testing.T, euid int, err error) *[]chownCall {
	t.Helper()
	var calls []chownCall
	oldEuid, oldChown := geteuid, chown
	geteuid = func() int { return euid }
	chown = func(name string, uid, gid int) error {
		calls = append(calls, chownCall{name, uid, gid})
		return err
	}
	t.Cleanup(func() { geteuid, chown = oldEuid, oldChown })
	return &calls
}

func ownerOfPath(t *testing.T, path string) fileOwner {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	o, ok := ownerOf(info)
	if !ok {
		t.Skip("no file owners on this platform")
	}
	return o
}

func TestEditNotRootKeepsOwnerWithoutChown(t *testing.T) {
	calls := fakeOwnerSeams(t, 1000, nil)
	p := writeConfig(t, commented)
	before := ownerOfPath(t, p)
	if code, _, errOut := runCmd(t, p, "domain-add", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if len(*calls) != 0 {
		t.Errorf("chown called as non-root: %+v", *calls)
	}
	if after := ownerOfPath(t, p); after != before {
		t.Errorf("owner %+v, want %+v", after, before)
	}
}

func TestEditAsRootChownsToOriginalOwner(t *testing.T) {
	calls := fakeOwnerSeams(t, 0, nil)
	p := writeConfig(t, commented)
	want := ownerOfPath(t, p)
	if code, _, errOut := runCmd(t, p, "domain-add", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if len(*calls) != 1 {
		t.Fatalf("chown calls %+v, want one", *calls)
	}
	c := (*calls)[0]
	if c.uid != want.uid || c.gid != want.gid {
		t.Errorf("chown to %d:%d, want %d:%d", c.uid, c.gid, want.uid, want.gid)
	}
	if filepath.Dir(c.name) != filepath.Dir(p) || c.name == p {
		t.Errorf("chown on %q, want the temp file next to %q", c.name, p)
	}
}

func TestEditAsRootChownFailureLeavesFile(t *testing.T) {
	fakeOwnerSeams(t, 0, os.ErrPermission)
	p := writeConfig(t, commented)
	code, _, errOut := runCmd(t, p, "domain-add", "example.org")
	if code == 0 || !strings.Contains(errOut, "permission denied") {
		t.Errorf("code %d, stderr %q; want the chown error", code, errOut)
	}
	if got := readFile(t, p); got != commented {
		t.Errorf("file changed:\n%s", got)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %d entries, want only the config file", len(entries))
	}
}

func TestEditAsRootNewFileNotChowned(t *testing.T) {
	calls := fakeOwnerSeams(t, 0, nil)
	p := filepath.Join(t.TempDir(), "eigenpost.yaml")
	if code, _, errOut := runCmd(t, p, "domain-add", "example.com"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if len(*calls) != 0 {
		t.Errorf("chown called for a new file: %+v", *calls)
	}
}

const carriedServers = `# Mail servers.
servers:
  # The old host, carried over.
  - domains: ["example.com", "example.org"] # both moved together
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}

  # The partner's own server.
  - domains:
      - example.com
    imap: {host: "partner.example.net", port: 993, tls: "tls"}
    smtp: {host: "partner.example.net", port: 465, tls: "tls"}
  - domains: ["*.example.com"]
    imap: {host: "sub.example.net", port: 993, tls: "tls"}
    smtp: {host: "sub.example.net", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`

func TestServerRemove(t *testing.T) {
	p := writeConfig(t, carriedServers)
	code, out, errOut := runCmd(t, p, "server-remove", "Example.COM")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	want := "Removed example.com from servers[0] (imap old.example.net).\n" +
		"Removed servers[1] (imap partner.example.net): example.com was its only domain.\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	// The emptied entry goes with its comment; the rest of the file stays as it was.
	wantFile := `# Mail servers.
servers:
  # The old host, carried over.
  - domains: ["example.org"] # both moved together
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
  - domains: ["*.example.com"]
    imap: {host: "sub.example.net", port: 993, tls: "tls"}
    smtp: {host: "sub.example.net", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`
	if got := readFile(t, p); got != wantFile {
		t.Errorf("file after edit:\n%s\nwant:\n%s", got, wantFile)
	}
	c := mustLoad(t, p)
	if s, ok := c.ServerFor("example.com"); ok {
		t.Errorf("example.com still routed to %+v", s.IMAP)
	}
	if s, ok := c.ServerFor("example.org"); !ok || s.IMAP.Host != "old.example.net" {
		t.Errorf("example.org = %+v, %v", s.IMAP, ok)
	}
}

func TestServerRemoveNotListed(t *testing.T) {
	p := writeConfig(t, carriedServers)
	// Only a listed entry is removed: a wildcard isn't taken apart for one of its domains.
	code, out, _ := runCmd(t, p, "server-remove", "sub.example.com")
	if code != 1 || out != "sub.example.com is not in any servers entry.\n" {
		t.Errorf("code %d, stdout %q", code, out)
	}
	if got := readFile(t, p); got != carriedServers {
		t.Errorf("the file changed:\n%s", got)
	}
	none := writeConfig(t, commented)
	if code, out, _ := runCmd(t, none, "server-remove", "example.net"); code != 1 || !strings.Contains(out, "not in any servers entry") {
		t.Errorf("code %d, stdout %q", code, out)
	}
	for _, args := range [][]string{{"server-remove"}, {"server-remove", "a.example", "b.example"}} {
		if code, _, _ := runCmd(t, p, args...); code != 2 {
			t.Errorf("%q: code %d, want 2", args, code)
		}
	}
	if code, _, errOut := runCmd(t, p, "server-remove", "alice@example.com"); code != 1 || !strings.Contains(errOut, "address") {
		t.Errorf("an address: code %d, stderr %q", code, errOut)
	}
}

func TestServerRemoveStillMatched(t *testing.T) {
	p := writeConfig(t, `servers:
  - domains: ["mail.example.com", "*.example.com"]
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
`)
	code, out, _ := runCmd(t, p, "server-remove", "mail.example.com")
	want := "Removed mail.example.com from servers[0] (imap old.example.net).\n" +
		"mail.example.com still matches *.example.com in servers[0].\n"
	if code != 0 || out != want {
		t.Errorf("code %d, stdout %q, want %q", code, out, want)
	}
}

func TestServerRemoveLastEntry(t *testing.T) {
	p := writeConfig(t, `signin:
  allow: ["example.com"]
servers:
  - domains: ["example.com"]
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
`)
	if code, _, errOut := runCmd(t, p, "server-remove", "example.com"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if got, want := readFile(t, p), "signin:\n  allow: [\"example.com\"]\nservers: []\n"; got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if _, ok := mustLoad(t, p).ServerFor("example.com"); ok {
		t.Error("example.com still has a server")
	}
}
