package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CommandUsage is the help text of `eigenpost config`.
const CommandUsage = `Usage: eigenpost config [--file PATH] <command>

Edits the operator configuration file (default: $EIGENPOST_CONFIG).
Changes apply when the backend restarts.

Commands:
  show                          print the access lists and server domains
  domain-add <domain>           add a domain to signin.allow
  domain-remove <domain>        remove a domain from signin.allow
  server-remove <domain>        remove a domain from the servers entries, and an
                                entry left with no domain, so the domain goes to
                                the bundled mail server
  allow <signin|addAccount> <entry>
  block <signin|addAccount> <entry>
  unlist <signin|addAccount> <entry>
                                remove an entry from the list's allow and block
`

// Exit codes of RunCommand.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// errNotListed is a removal of an entry that isn't there: reported, and the
// command exits non-zero, but the file is untouched.
var errNotListed = errors.New("not listed")

// RunCommand runs `eigenpost config <args>` and returns the exit code. envPath
// is EIGENPOST_CONFIG; --file overrides it. Edits go through the YAML node tree
// (comments and key order survive), the result is validated with Parse, and
// only a valid result is written, atomically. On any error the file is
// unchanged.
func RunCommand(args []string, stdout, stderr io.Writer, envPath string) int {
	fsFlags := flag.NewFlagSet("eigenpost config", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	file := fsFlags.String("file", envPath, "configuration file")
	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, CommandUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "eigenpost config: %v\n\n%s", err, CommandUsage)
		return exitUsage
	}
	rest := fsFlags.Args()
	if len(rest) == 0 {
		fmt.Fprint(stderr, CommandUsage)
		return exitUsage
	}
	cmd, operands := rest[0], rest[1:]
	if cmd == "help" {
		fmt.Fprint(stdout, CommandUsage)
		return exitOK
	}

	op, err := parseOp(cmd, operands)
	var ue usageError
	switch {
	case errors.As(err, &ue):
		fmt.Fprintf(stderr, "eigenpost config: %v\n\n%s", err, CommandUsage)
		return exitUsage
	case err != nil:
		fmt.Fprintf(stderr, "eigenpost config: %v\n", err) // an invalid entry
		return exitFail
	}
	if *file == "" {
		fmt.Fprintln(stderr, "eigenpost config: no configuration file: set EIGENPOST_CONFIG or pass --file")
		return exitUsage
	}

	if op == nil {
		if err := show(*file, stdout); err != nil {
			fmt.Fprintf(stderr, "eigenpost config: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if err := runEdit(*file, op, stdout, stderr); err != nil {
		if !errors.Is(err, errNotListed) {
			fmt.Fprintf(stderr, "eigenpost config: %v\n", err)
		}
		return exitFail
	}
	return exitOK
}

// usageError is a malformed command line (answered with the usage text), as
// opposed to a well-formed command with an invalid entry.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return usageError{fmt.Sprintf(format, args...)}
}

// editOp is one list edit. remove lists the keys an entry is removed from
// (unlist removes from both allow and block); add is the key it is added to.
type editOp struct {
	list   string // "signin" or "addAccount"
	add    string // "allow" or "block"; empty for a removal
	remove []string
	entry  string // lower-cased, validated
	// server is a domain to remove from the servers entries instead.
	server string
}

// parseOp validates the command and its operands. It returns nil for show.
func parseOp(cmd string, operands []string) (*editOp, error) {
	switch cmd {
	case "show":
		if len(operands) != 0 {
			return nil, usagef("show takes no arguments")
		}
		return nil, nil
	case "domain-add", "domain-remove":
		if len(operands) != 1 {
			return nil, usagef("%s takes one domain", cmd)
		}
		p, err := ParsePattern(operands[0])
		if err != nil {
			return nil, err
		}
		if strings.Contains(p.String(), "@") {
			return nil, fmt.Errorf("%q is an address, not a domain (use allow signin %s)", operands[0], operands[0])
		}
		op := &editOp{list: "signin", entry: p.String()}
		if cmd == "domain-add" {
			op.add = "allow"
		} else {
			op.remove = []string{"allow"}
		}
		return op, nil
	case "server-remove":
		if len(operands) != 1 {
			return nil, usagef("%s takes one domain", cmd)
		}
		p, err := ParsePattern(operands[0])
		if err != nil {
			return nil, err
		}
		if strings.Contains(p.String(), "@") {
			return nil, fmt.Errorf("%q is an address, not a domain", operands[0])
		}
		return &editOp{server: p.String()}, nil
	case "allow", "block", "unlist":
		if len(operands) != 2 {
			return nil, usagef("%s takes a list (signin or addAccount) and an entry", cmd)
		}
		list, err := listKey(operands[0])
		if err != nil {
			return nil, err
		}
		p, err := ParsePattern(operands[1])
		if err != nil {
			return nil, err
		}
		op := &editOp{list: list, entry: p.String()}
		if cmd == "unlist" {
			op.remove = []string{"allow", "block"}
		} else {
			op.add = cmd
		}
		return op, nil
	default:
		return nil, usagef("unknown command %q", cmd)
	}
}

func listKey(s string) (string, error) {
	switch strings.ToLower(s) {
	case "signin":
		return "signin", nil
	case "addaccount":
		return "addAccount", nil
	default:
		return "", usagef("unknown list %q (signin or addAccount)", s)
	}
}

// show prints the access lists, the servers' domain patterns and the human
// check's site key of a valid file.
func show(path string, w io.Writer) error {
	c, err := Load(path)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "File: %s\n\n", path)
	writeList(&b, "signin", c.signIn, "open to any address")
	b.WriteString("\n")
	writeList(&b, "addAccount", c.addAccount, "any mailbox")
	b.WriteString("\nservers:\n")
	if len(c.servers) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, e := range c.servers {
		fmt.Fprintf(&b, "  %s\n", strings.Join(patternStrings(e.domains), ", "))
	}
	if c.def != nil {
		b.WriteString("default: set\n")
	} else {
		b.WriteString("default: none\n")
	}
	if c.turnstileSiteKey != "" {
		fmt.Fprintf(&b, "turnstile: site key %s (needs EIGENPOST_TURNSTILE_SECRET)\n", c.turnstileSiteKey)
	} else {
		b.WriteString("turnstile: none\n")
	}
	_, err = io.WriteString(w, b.String())
	return err
}

func writeList(b *strings.Builder, name string, l AccessList, emptyAllow string) {
	fmt.Fprintf(b, "%s:\n", name)
	allow := "(empty: " + emptyAllow + ")"
	if len(l.allow) > 0 {
		allow = strings.Join(l.Allow(), ", ")
	}
	block := "(empty)"
	if len(l.block) > 0 {
		block = strings.Join(l.Block(), ", ")
	}
	fmt.Fprintf(b, "  allow: %s\n  block: %s\n", allow, block)
}

// runEdit applies op to the file at path: read (or start empty), edit the
// node tree, validate, write atomically.
func runEdit(path string, op *editOp, w, warn io.Writer) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved // replace the file, not the link
	}
	data, err := os.ReadFile(target)
	created := false
	mode := fs.FileMode(0o644) // the file holds no secrets; the server must read it
	var owner *fileOwner       // nil for a new file: it is the caller's
	switch {
	case errors.Is(err, fs.ErrNotExist):
		created, data = true, nil
	case err != nil:
		return err
	default:
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
		if o, ok := ownerOf(info); ok {
			owner = &o
		}
	}

	before, err := Parse(data)
	if err != nil {
		return fmt.Errorf("%s is invalid; fix it first: %w", path, err)
	}

	out, msg, changed, err := edit(data, op)
	if err != nil {
		return err
	}
	if !changed {
		fmt.Fprintln(w, msg)
		if op.add == "" {
			return errNotListed
		}
		return nil
	}

	after, err := Parse(out)
	if err != nil {
		return fmt.Errorf("refused, the result would be invalid: %w", err)
	}
	if err := writeAtomic(target, out, mode, owner, warn); err != nil {
		return err
	}
	if created {
		fmt.Fprintf(w, "Created %s.\n", path)
	}
	fmt.Fprintln(w, msg)
	switch {
	case !before.SignInRestricted() && after.SignInRestricted():
		fmt.Fprintf(w, "Sign-in is now limited to: %s\n", strings.Join(after.SignIn().Allow(), ", "))
	case before.SignInRestricted() && !after.SignInRestricted():
		fmt.Fprintln(w, "Sign-in is now open to any address.")
	}
	if op.server != "" {
		// A wildcard entry can still take the domain.
		for i, e := range after.servers {
			for _, p := range e.domains {
				if p.matchDomain(op.server) {
					fmt.Fprintf(w, "%s still matches %s in servers[%d].\n", op.server, p, i)
				}
			}
		}
	}
	return nil
}

// edit applies op to the YAML document and returns the new bytes and the
// message to print. changed is false when there is nothing to do (the entry
// is already there, or not there to remove).
func edit(data []byte, op *editOp) (out []byte, msg string, changed bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, "", false, err
	}
	// A file of only comments (or nothing) has no document node: start a
	// mapping and keep the original text above it.
	var prefix []byte
	if doc.Kind == 0 {
		if t := bytes.TrimSpace(data); len(t) > 0 {
			prefix = append(t, '\n', '\n')
		}
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, "", false, errors.New("the file is not a mapping (key: value)")
	}

	where := op.list + "." + op.add
	if op.server != "" {
		msg, changed, err := removeServerDomain(root, op.server)
		if err != nil || !changed {
			return nil, msg, false, err
		}
		out, err := encode(data, prefix, &doc)
		return out, msg, true, err
	}
	if op.add != "" {
		listNode, err := mappingValue(root, op.list, true)
		if err != nil {
			return nil, "", false, err
		}
		seq, err := sequenceValue(listNode, op.list+"."+op.add, op.add, true)
		if err != nil {
			return nil, "", false, err
		}
		if indexOf(seq, op.entry) >= 0 {
			return nil, fmt.Sprintf("%s is already in %s.", op.entry, where), false, nil
		}
		item := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: op.entry}
		if n := len(seq.Content); n > 0 {
			item.Style = seq.Content[n-1].Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)
		}
		seq.Content = append(seq.Content, item)
		msg = fmt.Sprintf("Added %s to %s.", op.entry, where)
	} else {
		var names, from []string
		listNode, err := mappingValue(root, op.list, false)
		if err != nil {
			return nil, "", false, err
		}
		for _, key := range op.remove {
			names = append(names, op.list+"."+key)
			if listNode == nil {
				continue
			}
			seq, err := sequenceValue(listNode, op.list+"."+key, key, false)
			if err != nil {
				return nil, "", false, err
			}
			if seq == nil {
				continue
			}
			kept := seq.Content[:0:0]
			for _, n := range seq.Content {
				if !sameEntry(n, op.entry) {
					kept = append(kept, n)
				}
			}
			if len(kept) != len(seq.Content) {
				seq.Content = kept
				from = append(from, op.list+"."+key)
			}
		}
		if len(from) == 0 {
			return nil, fmt.Sprintf("%s is not in %s.", op.entry, strings.Join(names, " or ")), false, nil
		}
		msg = fmt.Sprintf("Removed %s from %s.", op.entry, strings.Join(from, " and "))
	}
	out, err = encode(data, prefix, &doc)
	return out, msg, err == nil, err
}

// encode writes doc back as the file's text: prefix, then the document with
// the original's blank lines between top-level keys.
func encode(data, prefix []byte, doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	encoded := restoreBlankLines(data, doc.Content[0], buf.Bytes())
	return append(prefix, encoded...), nil
}

// removeServerDomain takes domain out of every servers entry's domains and
// drops an entry left with none. The message names each entry by its
// position in the file and its IMAP host.
func removeServerDomain(root *yaml.Node, domain string) (msg string, changed bool, err error) {
	notThere := fmt.Sprintf("%s is not in any servers entry.", domain)
	servers, err := sequenceValue(root, "servers", "servers", false)
	if err != nil || servers == nil {
		return notThere, false, err
	}
	var lines []string
	kept := servers.Content[:0:0]
	for i, entry := range servers.Content {
		if entry.Kind != yaml.MappingNode {
			return "", false, fmt.Errorf("servers[%d] (line %d) is not a mapping (key: value)", i, entry.Line)
		}
		domains, err := sequenceValue(entry, fmt.Sprintf("servers[%d].domains", i), "domains", false)
		if err != nil {
			return "", false, err
		}
		if domains == nil || indexOf(domains, domain) < 0 {
			kept = append(kept, entry)
			continue
		}
		left := domains.Content[:0:0]
		for _, n := range domains.Content {
			if !sameEntry(n, domain) {
				left = append(left, n)
			}
		}
		name := fmt.Sprintf("servers[%d]%s", i, imapHostOf(entry))
		if len(left) == 0 {
			lines = append(lines, fmt.Sprintf("Removed %s: %s was its only domain.", name, domain))
			continue
		}
		domains.Content = left
		kept = append(kept, entry)
		lines = append(lines, fmt.Sprintf("Removed %s from %s.", domain, name))
	}
	if len(lines) == 0 {
		return notThere, false, nil
	}
	servers.Content = kept
	return strings.Join(lines, "\n"), true, nil
}

// imapHostOf is " (imap <host>)" for an entry that names its IMAP host.
func imapHostOf(entry *yaml.Node) string {
	imap, err := mappingValue(entry, "imap", false)
	if err != nil || imap == nil {
		return ""
	}
	for i := 0; i+1 < len(imap.Content); i += 2 {
		if imap.Content[i].Value == "host" && imap.Content[i+1].Kind == yaml.ScalarNode {
			return " (imap " + imap.Content[i+1].Value + ")"
		}
	}
	return ""
}

// mappingValue returns the mapping under key in m. A missing or null value is
// created when create is set (else nil); any other kind is an error.
func mappingValue(m *yaml.Node, key string, create bool) (*yaml.Node, error) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		v := m.Content[i+1]
		switch {
		case v.Kind == yaml.MappingNode:
			return v, nil
		case isNull(v):
			if !create {
				return nil, nil
			}
			n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", LineComment: v.LineComment}
			m.Content[i+1] = n
			return n, nil
		default:
			return nil, fmt.Errorf("%s (line %d) is not a mapping (key: value)", key, v.Line)
		}
	}
	if !create {
		return nil, nil
	}
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return n, nil
}

// sequenceValue is mappingValue for a list.
func sequenceValue(m *yaml.Node, name, key string, create bool) (*yaml.Node, error) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		v := m.Content[i+1]
		switch {
		case v.Kind == yaml.SequenceNode:
			return v, nil
		case isNull(v):
			if !create {
				return nil, nil
			}
			n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", LineComment: v.LineComment}
			m.Content[i+1] = n
			return n, nil
		default:
			return nil, fmt.Errorf("%s (line %d) is not a list", name, v.Line)
		}
	}
	if !create {
		return nil, nil
	}
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return n, nil
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

// sameEntry compares a list item with a validated entry the way the matcher
// reads them: trimmed and lower-cased.
func sameEntry(n *yaml.Node, entry string) bool {
	return n.Kind == yaml.ScalarNode && strings.ToLower(strings.TrimSpace(n.Value)) == entry
}

func indexOf(seq *yaml.Node, entry string) int {
	for i, n := range seq.Content {
		if sameEntry(n, entry) {
			return i
		}
	}
	return -1
}

// restoreBlankLines puts back the blank line the encoder drops before a
// top-level key (and its head comment) where the original file had one.
func restoreBlankLines(orig []byte, root *yaml.Node, out []byte) []byte {
	origLines := strings.Split(string(orig), "\n")
	spaced := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i]
		if k.Line == 0 {
			continue // added by the edit
		}
		above := k.Line - 1 // 1-based line just above the key's block
		if k.HeadComment != "" {
			above -= strings.Count(k.HeadComment, "\n") + 1
		}
		if above >= 1 && above <= len(origLines) && strings.TrimSpace(origLines[above-1]) == "" {
			spaced[k.Value] = true
		}
	}
	if len(spaced) == 0 {
		return out
	}

	lines := strings.Split(string(out), "\n")
	res := make([]string, 0, len(lines)+len(spaced))
	blockStart := -1 // index in res of the first comment line above a key
	for _, line := range lines {
		isComment := strings.HasPrefix(line, "#")
		if isComment {
			if blockStart < 0 {
				blockStart = len(res)
			}
			res = append(res, line)
			continue
		}
		start := blockStart
		blockStart = -1
		key, _, ok := strings.Cut(line, ":")
		if !ok || line == "" || line[0] == ' ' || line[0] == '-' || !spaced[key] {
			res = append(res, line)
			continue
		}
		if start < 0 {
			start = len(res)
		}
		if start > 0 && res[start-1] != "" {
			res = append(res[:start], append([]string{""}, res[start:]...)...)
		}
		res = append(res, line)
	}
	return []byte(strings.Join(res, "\n"))
}

// fileOwner is a file's owner and group.
type fileOwner struct{ uid, gid int }

// The seams for running as root, replaced in tests.
var (
	geteuid = os.Geteuid
	chown   = os.Chown
)

// writeAtomic writes data next to path in a temp file, syncs it, sets mode
// and renames it over path. Running as root (make in the dev container, on a
// bind mount), it first gives the temp file owner, so the file stays the host
// user's; otherwise the new file is already the caller's. On error the temp
// file is removed and path is untouched. A failure to sync the directory
// after the rename is only a warning on warn: the new file is already in
// place.
func writeAtomic(path string, data []byte, mode fs.FileMode, owner *fileOwner, warn io.Writer) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				err = errors.Join(err, rmErr)
			}
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err = tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	// chown before chmod: chown may clear mode bits.
	if owner != nil && geteuid() == 0 {
		if err = chown(tmpName, owner.uid, owner.gid); err != nil {
			return err
		}
	}
	if err = os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err = os.Rename(tmpName, path); err != nil {
		return err
	}
	// Make the rename durable.
	if d, derr := os.Open(dir); derr == nil {
		serr := d.Sync()
		cerr := d.Close()
		if serr != nil || cerr != nil {
			fmt.Fprintf(warn, "eigenpost config: warning: syncing %s: %v\n", dir, errors.Join(serr, cerr))
		}
	} else {
		fmt.Fprintf(warn, "eigenpost config: warning: syncing %s: %v\n", dir, derr)
	}
	return nil
}
