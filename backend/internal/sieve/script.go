package sieve

import (
	"slices"
	"strings"
)

// ScriptName is the script Eigenpost keeps its rules in, and creates and
// activates for the auto-reply when the account has no active script.
// A stored name kept from before the rename: the script lives on people's mail servers.
const ScriptName = "imapio"

// Eigenpost owns marked blocks inside a script: a header comment line
// `# imapio:<name> <json>`, Sieve text, and a footer `# imapio:<name> end`.
// The JSON on the header is the block's source of truth; the text between is
// regenerated on every save, and nothing outside a block is ever changed.
const (
	// A stored name kept from before the rename: saved scripts carry these markers.
	markerPrefix   = "# imapio:"
	blockAutoReply = "auto-reply"
	blockRules     = "rules"
)

// blockOrder is the order Eigenpost's blocks run in. The auto-reply comes first
// so that a rule's stop can't skip it.
var blockOrder = []string{blockAutoReply, blockRules}

// requireMarker ends the one require line Eigenpost writes for its rules. Sieve
// accepts require only before every other command, so it can't live inside
// the rules block, which follows the auto-reply's commands. A stored name kept
// from before the rename, like the block markers.
const requireMarker = "# imapio:require"

func blockHeaderPrefix(name string) string { return markerPrefix + name + " " }
func blockFooter(name string) string       { return markerPrefix + name + " end" }

// isBlockHeader reports whether line is name's header: the prefix, then a
// JSON object.
func isBlockHeader(line, name string) bool {
	prefix := blockHeaderPrefix(name)
	return strings.HasPrefix(line, prefix) && strings.HasPrefix(strings.TrimSpace(line[len(prefix):]), "{")
}

// isAnyBlockHeader reports whether line starts one of Eigenpost's blocks.
func isAnyBlockHeader(line string) bool {
	for _, name := range blockOrder {
		if isBlockHeader(line, name) {
			return true
		}
	}
	return false
}

// lexState is where a line of a script starts: in code, or inside a token
// that runs over lines. A marker counts only on a line that starts in code,
// so a quoted string, a bracket comment or a text: literal can hold any line.
type lexState int

const (
	lexCode lexState = iota
	lexString
	lexBracketComment
	lexText
)

// scanLines calls fn for each line of script: its byte range (end includes
// the line break), the line without its line break, and whether it starts
// in code. fn returns false to stop.
func scanLines(script string, fn func(start, end int, line string, code bool) bool) {
	state := lexCode
	for pos := 0; pos < len(script); {
		lineEnd := lineAfter(script, pos)
		line := strings.TrimRight(script[pos:lineEnd], "\r\n")
		if !fn(pos, lineEnd, line, state == lexCode) {
			return
		}
		state = stateAfter(line, state)
		pos = lineEnd
	}
}

// stateAfter returns the lexer state after line, given the state it started
// in (RFC 5228 §2.2-2.4: hash and bracket comments, quoted strings with
// backslash escapes, and text: literals ending at a line holding only a dot).
func stateAfter(line string, state lexState) lexState {
	if state == lexText {
		if line == "." {
			return lexCode
		}
		return lexText
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch state {
		case lexString:
			if c == '\\' {
				i++
			} else if c == '"' {
				state = lexCode
			}
		case lexBracketComment:
			if c == '*' && i+1 < len(line) && line[i+1] == '/' {
				state = lexCode
				i++
			}
		default:
			switch {
			case c == '"':
				state = lexString
			case c == '#':
				return lexCode
			case c == '/' && i+1 < len(line) && line[i+1] == '*':
				state = lexBracketComment
				i++
			case isTextStart(line, i):
				return lexText
			}
		}
	}
	return state
}

// isTextStart reports whether a text: literal starts at line[i]: the word at
// a token boundary, then only blanks or a hash comment to the line's end.
func isTextStart(line string, i int) bool {
	const word = "text:"
	if len(line)-i < len(word) || !strings.EqualFold(line[i:i+len(word)], word) {
		return false
	}
	if i > 0 && isIdentifierByte(line[i-1]) {
		return false
	}
	rest := strings.TrimLeft(line[i+len(word):], " \t")
	return rest == "" || rest[0] == '#'
}

func isIdentifierByte(c byte) bool {
	return c == '_' || c == ':' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// findBlock returns the byte range of name's block in script: from the
// start of a header line through the end of the first footer line after it
// (its line break included). A header with no footer after it is not a
// block; of several headers before one footer, the last one starts the
// block.
func findBlock(script, name string) (start, end int, ok bool) {
	start = -1
	footer := blockFooter(name)
	scanLines(script, func(pos, lineEnd int, line string, code bool) bool {
		switch {
		case !code:
		case strings.TrimRight(line, " \t") == footer:
			if start >= 0 {
				end, ok = lineEnd, true
				return false
			}
		case isBlockHeader(line, name):
			start = pos
		}
		return true
	})
	if !ok {
		return 0, 0, false
	}
	return start, end, true
}

// blockJSON returns the JSON on block's header line.
func blockJSON(block, name string) string {
	line, _, _ := strings.Cut(block, "\n")
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimRight(line, "\r"), blockHeaderPrefix(name)))
}

// removeBlock returns script without name's block (unchanged when it has
// none).
func removeBlock(script, name string) string {
	start, end, ok := findBlock(script, name)
	if !ok {
		return script
	}
	return script[:start] + script[end:]
}

// extractBlock returns name's block and script without it. The block always
// ends in a line break, so whatever follows it elsewhere starts on its own
// line.
func extractBlock(script, name string) (block, rest string, ok bool) {
	start, end, ok := findBlock(script, name)
	if !ok {
		return "", script, false
	}
	block = script[start:end]
	if !strings.HasSuffix(block, "\n") {
		block += "\r\n"
	}
	return block, script[:start] + script[end:], true
}

// replaceBlock puts block where name's block is in script. ok is false when
// script has none.
func replaceBlock(script, name, block string) (string, bool) {
	start, end, ok := findBlock(script, name)
	if !ok {
		return script, false
	}
	return script[:start] + block + script[end:], true
}

// insertBlock adds name's block to a script that has none: right after the
// last of Eigenpost's blocks that runs before it, else after the script's
// leading require lines and comments (where it stays before any of Eigenpost's
// later blocks).
func insertBlock(script, name, block string) string {
	pos := -1
	for _, earlier := range blockOrder[:max(slices.Index(blockOrder, name), 0)] {
		if _, end, ok := findBlock(script, earlier); ok && end > pos {
			pos = end
		}
	}
	if pos < 0 {
		pos = insertionPoint(script)
	}
	head := script[:pos]
	if head != "" && !strings.HasSuffix(head, "\n") {
		head += "\r\n"
	}
	return head + block + script[pos:]
}

// findRequireLine returns the byte range of Eigenpost's require line, line
// break included.
func findRequireLine(script string) (start, end int, ok bool) {
	scanLines(script, func(pos, lineEnd int, line string, code bool) bool {
		trimmed := strings.TrimRight(line, " \t")
		if code && strings.HasPrefix(trimmed, "require [") && strings.HasSuffix(trimmed, "]; "+requireMarker) {
			start, end, ok = pos, lineEnd, true
			return false
		}
		return true
	})
	return start, end, ok
}

// setRequire makes Eigenpost's require line name exts: replaced where it is,
// added as the script's first line when missing, and removed when exts is
// empty. Nothing else in script changes.
func setRequire(script string, exts []string) string {
	line := ""
	if len(exts) > 0 {
		quoted := make([]string, len(exts))
		for i, e := range exts {
			quoted[i] = sieveString(e)
		}
		line = "require [" + strings.Join(quoted, ", ") + "]; " + requireMarker + "\r\n"
	}
	if start, end, ok := findRequireLine(script); ok {
		return script[:start] + line + script[end:]
	}
	return line + script
}

// insertionPoint returns the offset just after script's leading require
// commands, comments and blank lines (RFC 5228 §3.2: require comes before
// any other command), stopping early at one of Eigenpost's block headers.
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
			if (j == 0 || script[j-1] == '\n') && isAnyBlockHeader(strings.TrimRight(script[j:lineAfter(script, j)], "\r\n")) {
				return last
			}
			i = lineAfter(script, j)
		case strings.HasPrefix(rest, "/*"):
			k := strings.Index(rest[2:], "*/")
			if k < 0 {
				return last
			}
			i = endOfLine(script, j+2+k+2)
		case isRequire(rest):
			k := statementEnd(rest)
			if k < 0 {
				return last
			}
			i = endOfLine(script, j+k)
		default:
			return last
		}
		last = i
	}
	return last
}

// endOfLine returns i moved past blanks and one line break, so what is
// inserted there starts a line of its own.
func endOfLine(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if strings.HasPrefix(s[i:], "\r\n") {
		return i + 2
	}
	if strings.HasPrefix(s[i:], "\n") {
		return i + 1
	}
	return i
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

// sieveString renders s as a Sieve quoted string (RFC 5228 §2.4.2):
// backslash and double quote are escaped; line breaks are kept.
func sieveString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}
