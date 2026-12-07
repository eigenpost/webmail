package sieve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// AutoReply is a person's out-of-office reply. It lives as a
// block Eigenpost owns inside the active script; the JSON of these fields on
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

// The block's marker lines.
const (
	autoReplyHeader = markerPrefix + blockAutoReply + " "
	autoReplyFooter = markerPrefix + blockAutoReply + " end"
)

// AutoReplyScriptName is the script Eigenpost creates and activates when the
// account has no active script: its own, where the rules live too.
const AutoReplyScriptName = ScriptName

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
	start, end, ok := findBlock(script, blockAutoReply)
	if !ok {
		return AutoReply{}, false
	}
	var a AutoReply
	if err := json.Unmarshal([]byte(blockJSON(script[start:end], blockAutoReply)), &a); err != nil {
		return AutoReply{}, false
	}
	return a, true
}

// RemoveAutoReply returns script without its block (unchanged when it has
// none).
func RemoveAutoReply(script string) string {
	return removeBlock(script, blockAutoReply)
}

// ExtractAutoReply returns script's block and script without it. ok is false
// when script has no block.
func ExtractAutoReply(script string) (block, rest string, ok bool) {
	return extractBlock(script, blockAutoReply)
}

// InsertAutoReply puts block into script right after its leading require
// lines and comments, so the block's own require stays legal and the block
// runs before the person's rules and Eigenpost's (a rule's stop can't skip it).
// A block already in script is replaced.
func InsertAutoReply(script, block string) string {
	return insertBlock(RemoveAutoReply(script), blockAutoReply, block)
}
