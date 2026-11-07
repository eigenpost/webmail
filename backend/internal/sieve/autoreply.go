package sieve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// AutoReply is a person's out-of-office reply (specs/023 R2). It lives as a
// block Imapio owns inside the active script; the JSON of these fields on
// the block's header line is the source of truth, and the Sieve under it is
// regenerated on every save.
type AutoReply struct {
	On      bool   `json:"on"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// Start and End are YYYY-MM-DD, or empty for no limit. Callers set them
	// only where the server supports "date" and "relational".
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
	Days  int    `json:"days"`
}

// The block's marker lines (specs/023 contracts/essentials.md §1).
const (
	autoReplyHeader = "# imapio:auto-reply "
	autoReplyFooter = "# imapio:auto-reply end"
)

// AutoReplyScriptName is the script Imapio creates and activates when the
// account has no active script.
const AutoReplyScriptName = "imapio"

// autoReplyGuards keep the reply away from lists, bulk mail and other
// automatic mail; every block's test includes them.
var autoReplyGuards = []string{
	`not exists "list-id"`,
	`not header :contains "precedence" ["bulk", "list", "junk"]`,
	`not header :matches "auto-submitted" "auto-*"`,
}

// AutoReplyBlock returns the block for a: the header line with a's JSON,
// the require line, the test (the dates, when set, then the guards; or
// `false` when a is off, keeping the text for next time), the vacation
// action and the footer, every line ending in CRLF. address is the
// account's address for :from and :addresses; empty leaves both out.
func AutoReplyBlock(a AutoReply, address string) (string, error) {
	var header bytes.Buffer
	enc := json.NewEncoder(&header)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(a); err != nil {
		return "", fmt.Errorf("sieve: auto-reply header: %w", err)
	}

	var tests []string
	if a.On {
		if a.Start != "" {
			tests = append(tests, `currentdate :value "ge" "date" `+sieveString(a.Start))
		}
		if a.End != "" {
			tests = append(tests, `currentdate :value "le" "date" `+sieveString(a.End))
		}
	}
	dates := len(tests) > 0
	tests = append(tests, autoReplyGuards...)

	var b strings.Builder
	b.WriteString(autoReplyHeader)
	b.WriteString(strings.TrimRight(header.String(), "\n"))
	b.WriteString("\r\n")
	if dates {
		b.WriteString(`require ["vacation", "date", "relational"];` + "\r\n")
	} else {
		b.WriteString(`require ["vacation"];` + "\r\n")
	}
	if a.On {
		b.WriteString("if allof (")
		b.WriteString(strings.Join(tests, ",\r\n          "))
		b.WriteString(") {\r\n")
	} else {
		b.WriteString("if false {\r\n")
	}
	b.WriteString("  vacation :days ")
	b.WriteString(strconv.Itoa(a.Days))
	b.WriteString(" :subject ")
	b.WriteString(sieveString(a.Subject))
	if address != "" {
		b.WriteString(" :from ")
		b.WriteString(sieveString(address))
		b.WriteString(" :addresses [")
		b.WriteString(sieveString(address))
		b.WriteString("]")
	}
	b.WriteString(" ")
	b.WriteString(sieveString(crlf(a.Body)))
	b.WriteString(";\r\n}\r\n")
	b.WriteString(autoReplyFooter)
	b.WriteString("\r\n")
	return b.String(), nil
}

// sieveString renders s as a Sieve quoted string (RFC 5228 §2.4.2):
// backslash and double quote are escaped; line breaks are kept.
func sieveString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// crlf turns every line break in s into CRLF.
func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// ParseAutoReply reads the block in script. ok is false when there is no
// block, or its markers or header JSON are broken: such a script reads as
// off.
func ParseAutoReply(script string) (AutoReply, bool) {
	start, end, ok := findAutoReply(script)
	if !ok {
		return AutoReply{}, false
	}
	return parseHeader(script[start:end])
}

// parseHeader decodes the JSON on block's first line.
func parseHeader(block string) (AutoReply, bool) {
	line, _, _ := strings.Cut(block, "\n")
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimRight(line, "\r"), autoReplyHeader))
	var a AutoReply
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return AutoReply{}, false
	}
	return a, true
}

// RemoveAutoReply returns script without its block (unchanged when it has
// none).
func RemoveAutoReply(script string) string {
	start, end, ok := findAutoReply(script)
	if !ok {
		return script
	}
	return script[:start] + script[end:]
}

// ExtractAutoReply returns script's block and script without it. ok is false
// when script has no block.
func ExtractAutoReply(script string) (block, rest string, ok bool) {
	start, end, ok := findAutoReply(script)
	if !ok {
		return "", script, false
	}
	block = script[start:end]
	if !strings.HasSuffix(block, "\n") {
		block += "\r\n"
	}
	return block, script[:start] + script[end:], true
}

// InsertAutoReply puts block into script right after its leading require
// lines and comments, so the block's own require stays legal and the block
// runs before the person's rules (a rule's stop can't skip it). A block
// already in script is replaced.
func InsertAutoReply(script, block string) string {
	script = RemoveAutoReply(script)
	pos := insertionPoint(script)
	head := script[:pos]
	if head != "" && !strings.HasSuffix(head, "\n") {
		head += "\r\n"
	}
	return head + block + script[pos:]
}

// MoveAutoReply moves the block from one script to another (activating
// another script). moved is false, and both are unchanged, when from has no
// block.
func MoveAutoReply(from, to string) (newFrom, newTo string, moved bool) {
	block, rest, ok := ExtractAutoReply(from)
	if !ok {
		return from, to, false
	}
	return rest, InsertAutoReply(to, block), true
}

// findAutoReply returns the byte range of script's block: from the start of
// a header line through the end of the first footer line after it (its line
// break included). A header with no footer after it is not a block; of
// several headers before one footer, the last one starts the block. Inside a
// block, lines within a quoted string are text, not markers: a body can hold
// any line.
func findAutoReply(script string) (start, end int, ok bool) {
	start = -1
	inQuote := false
	for pos := 0; pos < len(script); {
		next := strings.IndexByte(script[pos:], '\n')
		lineEnd := len(script)
		if next >= 0 {
			lineEnd = pos + next + 1
		}
		line := strings.TrimRight(script[pos:lineEnd], "\r\n")
		switch {
		case !inQuote && strings.TrimRight(line, " \t") == autoReplyFooter:
			if start >= 0 {
				return start, lineEnd, true
			}
		case !inQuote && strings.HasPrefix(line, autoReplyHeader) &&
			strings.HasPrefix(strings.TrimSpace(line[len(autoReplyHeader):]), "{"):
			start = pos
		case start >= 0:
			inQuote = quoteOpenAfter(line, inQuote)
		}
		pos = lineEnd
	}
	return 0, 0, false
}

// quoteOpenAfter reports whether a Sieve quoted string is still open after
// line, given whether one was open before it. A # outside a string starts a
// comment.
func quoteOpenAfter(line string, inQuote bool) bool {
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case inQuote && c == '\\':
			i++
		case c == '"':
			inQuote = !inQuote
		case !inQuote && c == '#':
			return false
		}
	}
	return inQuote
}

// insertionPoint returns the offset just after script's leading require
// commands, comments and blank lines (RFC 5228 §3.2: require comes before
// any other command).
func insertionPoint(script string) int {
	last := 0
	i := 0
	for i < len(script) {
		j := i
		for j < len(script) && strings.IndexByte(" \t\r\n", script[j]) >= 0 {
			j++
		}
		if j >= len(script) {
			break
		}
		rest := script[j:]
		switch {
		case rest[0] == '#':
			i = lineAfter(script, j)
		case strings.HasPrefix(rest, "/*"):
			k := strings.Index(rest[2:], "*/")
			if k < 0 {
				return last
			}
			i = j + 2 + k + 2
		case isRequire(rest):
			k := statementEnd(rest)
			if k < 0 {
				return last
			}
			i = j + k
			for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
				i++
			}
			if strings.HasPrefix(script[i:], "\r\n") {
				i += 2
			} else if strings.HasPrefix(script[i:], "\n") {
				i++
			}
		default:
			return last
		}
		last = i
	}
	return last
}

// lineAfter returns the offset after the line break that ends the line
// containing offset i, or len(s).
func lineAfter(s string, i int) int {
	k := strings.IndexByte(s[i:], '\n')
	if k < 0 {
		return len(s)
	}
	return i + k + 1
}

// isRequire reports whether s starts with the require command. Sieve
// identifiers ignore case.
func isRequire(s string) bool {
	const word = "require"
	if len(s) <= len(word) || !strings.EqualFold(s[:len(word)], word) {
		return false
	}
	return strings.IndexByte(" \t\r\n[\"", s[len(word)]) >= 0
}

// statementEnd returns the offset just after the semicolon ending the
// command at the start of s, skipping quoted strings, or -1.
func statementEnd(s string) int {
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inQuote && c == '\\':
			i++
		case c == '"':
			inQuote = !inQuote
		case !inQuote && c == ';':
			return i + 1
		}
	}
	return -1
}
