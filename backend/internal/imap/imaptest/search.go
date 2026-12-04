package imaptest

import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// handleSearch responds to SEARCH/UID SEARCH (isUID selects which). rest is
// everything after the verb, e.g. `OR (SUBJECT "kw") (FROM "kw") OR (FROM
// "kw") (BODY "kw")` -- the wire form go-imap/v2's imapclient encodes for an
// imap.SearchCriteria built from Header{Subject,From}/Body fields combined
// via Or (see search.go's searchCriteriaFor). Supports the
// HEADER/SUBJECT/FROM/TO/BODY/TEXT/ALL, flag and keyword, SINCE/BEFORE/ON,
// LARGER/SMALLER and UID search keys, "(" ")" grouping, NOT and OR, which
// is all Session.Search (search.go) and this package's tests need --
// deliberately not a full IMAP search-key grammar. Writes one untagged
// "* SEARCH <n1> <n2> ..." response (sequence numbers for plain SEARCH, UIDs
// for UID SEARCH, per RFC 3501 §7.2.5), preserving the matched messages'
// order within the currently-selected folder's Folder.Messages slice.
func (s *Server) handleSearch(cs *connState, w *bufio.Writer, tag string, isUID bool, rest string) {
	s.mu.Lock()
	quirk := s.fromSearchQuirk
	s.mu.Unlock()
	if quirk {
		for _, m := range greenmailFromValueRe.FindAllStringSubmatch(rest, -1) {
			if strings.ContainsAny(m[1], " :,;(") {
				writeLine(w, tag+" BAD Search command not supported")
				w.Flush()
				return
			}
		}
	}

	// RETURN (COUNT), RFC 4731: the only ESEARCH form any caller sends.
	const returnCount = "RETURN (COUNT)"
	countOnly := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(rest)), returnCount)
	if countOnly {
		rest = strings.TrimSpace(rest)[len(returnCount):]
	}

	tokens := tokenizeSearchKeys(rest)
	pred, _, err := parseSearchKeySeq(tokens, 0)
	if err != nil {
		writeLine(w, tag+" BAD "+err.Error())
		w.Flush()
		return
	}

	selected := cs.selected
	folder := s.visible(cs, s.resolveFolder(selected))

	var matches []uint32
	for i, m := range folder.Messages {
		if !pred(m) {
			continue
		}
		if isUID {
			matches = append(matches, m.UID)
		} else {
			matches = append(matches, uint32(i+1))
		}
	}

	if countOnly {
		uidTag := ""
		if isUID {
			uidTag = " UID"
		}
		writeLine(w, fmt.Sprintf(`* ESEARCH (TAG %q)%s COUNT %d`, tag, uidTag, len(matches)))
		writeLine(w, tag+" OK SEARCH completed")
		w.Flush()
		return
	}

	var b strings.Builder
	b.WriteString("* SEARCH")
	for _, v := range matches {
		fmt.Fprintf(&b, " %d", v)
	}
	writeLine(w, b.String())

	verb := "SEARCH"
	if isUID {
		verb = "UID SEARCH"
	}
	writeLine(w, tag+" OK "+verb+" completed")
	w.Flush()
}

// handleSort responds to UID SORT (isUID selects which; plain SORT is not
// exercised by any current caller but handled the same way for symmetry
// with handleSearch). Only supports the exact shape Session.ListMessages
// actually sends (messages.go's sortedUIDsNewestFirst): sort criteria
// "(REVERSE DATE)" and search criteria "ALL" -- deliberately not a full SORT
// grammar, matching handleSearch's own "deliberately not a full IMAP
// search-key grammar" convention. Writes one untagged "* SORT <n1> <n2> ..."
// response (sequence numbers or UIDs per isUID), with the currently-selected
// folder's messages ordered by Message.Date descending.
func (s *Server) handleSort(cs *connState, w *bufio.Writer, tag string, isUID bool, rest string) {
	rest = strings.TrimSpace(rest)
	const wantPrefix = "(reverse date) utf-8 all"
	if !strings.EqualFold(rest, wantPrefix) {
		writeLine(w, tag+" BAD unsupported SORT criteria (fake server only supports (REVERSE DATE) UTF-8 ALL)")
		w.Flush()
		return
	}

	selected := cs.selected
	folder := s.visible(cs, s.resolveFolder(selected))

	ordered := make([]Message, len(folder.Messages))
	copy(ordered, folder.Messages)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Date.After(ordered[j].Date)
	})

	var b strings.Builder
	b.WriteString("* SORT")
	for _, m := range ordered {
		if isUID {
			fmt.Fprintf(&b, " %d", m.UID)
		} else {
			// Sequence number of this message within its original
			// (unsorted) position, matching handleSearch's own sequence-
			// number convention (1-based index into folder.Messages).
			for origIdx, orig := range folder.Messages {
				if orig.UID == m.UID {
					fmt.Fprintf(&b, " %d", origIdx+1)
					break
				}
			}
		}
	}
	writeLine(w, b.String())

	verb := "SORT"
	if isUID {
		verb = "UID SORT"
	}
	writeLine(w, tag+" OK "+verb+" completed")
	w.Flush()
}

// searchPredicate reports whether a Message matches one parsed IMAP
// search key (or combination thereof).
type searchPredicate func(Message) bool

// searchToken is one token from tokenizeSearchKeys: either a bare atom
// (keyword like OR/HEADER/SUBJECT, or a paren) or a quoted string value.
type searchToken struct {
	text   string
	quoted bool
}

// tokenizeSearchKeys splits a raw SEARCH command's argument string into
// atoms, parens, and quoted-string values. It only needs to understand
// double-quoted strings (go-imap/v2's imapwire.Encoder.String always quotes
// short ASCII values, which is all this harness's tests send) -- it does not
// handle IMAP literal syntax ("{n}\r\n...").
func tokenizeSearchKeys(s string) []searchToken {
	var tokens []searchToken
	n := len(s)
	i := 0
	for i < n {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '(' || c == ')':
			tokens = append(tokens, searchToken{text: string(c)})
			i++
		case c == '"':
			j := i + 1
			for j < n {
				if s[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if s[j] == '"' {
					break
				}
				j++
			}
			raw := s[i+1 : j]
			tokens = append(tokens, searchToken{text: unescapeQuoted(raw), quoted: true})
			i = j + 1
		default:
			j := i
			for j < n && s[j] != ' ' && s[j] != '\t' && s[j] != '(' && s[j] != ')' {
				j++
			}
			tokens = append(tokens, searchToken{text: s[i:j]})
			i = j
		}
	}
	return tokens
}

// unescapeQuoted reverses imapwire.Encoder.Quoted's backslash-escaping of
// '"' and '\\' within a quoted string's raw contents.
func unescapeQuoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// parseSearchKeySeq parses a (possibly empty) sequence of search keys
// starting at pos, implicitly AND-ing them together (RFC 3501 §6.4.4: a
// space-separated list of search keys is their intersection), stopping at
// end of input or at an unconsumed ")" (used by parseParenGroup/OR to find
// the end of one grouped operand). Returns the combined predicate and the
// position just past the last consumed token.
func parseSearchKeySeq(tokens []searchToken, pos int) (searchPredicate, int, error) {
	var preds []searchPredicate
	for pos < len(tokens) && !(tokens[pos].text == ")" && !tokens[pos].quoted) {
		pred, next, err := parseSearchKey(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		preds = append(preds, pred)
		pos = next
	}
	return func(m Message) bool {
		for _, p := range preds {
			if !p(m) {
				return false
			}
		}
		return true
	}, pos, nil
}

// parseSearchKey parses exactly one search key at pos (HEADER/SUBJECT/FROM/
// TO/BODY/TEXT/ALL/OR/a parenthesized group) and returns its predicate and
// the position just past it.
func parseSearchKey(tokens []searchToken, pos int) (searchPredicate, int, error) {
	if pos >= len(tokens) {
		return nil, pos, fmt.Errorf("Server: SEARCH: unexpected end of search key")
	}
	tok := tokens[pos]
	if tok.quoted {
		return nil, pos, fmt.Errorf("Server: SEARCH: unexpected string %q, want a search key", tok.text)
	}

	switch strings.ToUpper(tok.text) {
	case "(":
		return parseParenGroup(tokens, pos)
	case "OR":
		left, next, err := parseParenGroup(tokens, pos+1)
		if err != nil {
			return nil, pos, err
		}
		right, next2, err := parseParenGroup(tokens, next)
		if err != nil {
			return nil, pos, err
		}
		return func(m Message) bool {
			return left(m) || right(m)
		}, next2, nil
	case "SEEN", "ANSWERED", "DELETED", "DRAFT", "FLAGGED":
		flag := `\` + strings.ToUpper(tok.text[:1]) + strings.ToLower(tok.text[1:])
		return func(m Message) bool { return hasFlag(m, flag) }, pos + 1, nil
	case "UNSEEN", "UNANSWERED", "UNDELETED", "UNDRAFT", "UNFLAGGED":
		flag := `\` + strings.ToUpper(tok.text[2:3]) + strings.ToLower(tok.text[3:])
		return func(m Message) bool { return !hasFlag(m, flag) }, pos + 1, nil
	case "NOT":
		inner, next, err := parseSearchKey(tokens, pos+1)
		if err != nil {
			return nil, pos, err
		}
		return func(m Message) bool { return !inner(m) }, next, nil
	case "KEYWORD", "UNKEYWORD":
		flag, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		want := strings.EqualFold(tok.text, "KEYWORD")
		return func(m Message) bool { return hasFlag(m, flag) == want }, next, nil
	case "SINCE", "BEFORE", "ON":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		day, err := time.Parse("2-Jan-2006", value)
		if err != nil {
			return nil, pos, fmt.Errorf("Server: SEARCH: %s: bad date %q", tok.text, value)
		}
		key := strings.ToUpper(tok.text)
		return func(m Message) bool {
			y, mo, d := m.Date.Date()
			got := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
			switch key {
			case "SINCE":
				return !got.Before(day)
			case "BEFORE":
				return got.Before(day)
			default:
				return got.Equal(day)
			}
		}, next, nil
	case "LARGER", "SMALLER":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return nil, pos, fmt.Errorf("Server: SEARCH: %s: bad size %q", tok.text, value)
		}
		larger := strings.EqualFold(tok.text, "LARGER")
		return func(m Message) bool {
			if larger {
				return uint64(m.size()) > n
			}
			return uint64(m.size()) < n
		}, next, nil
	case "UID":
		if pos+1 >= len(tokens) {
			return nil, pos, fmt.Errorf("Server: SEARCH: UID needs a set")
		}
		set := tokens[pos+1].text
		return func(m Message) bool { return MatchesSet(set, m.UID) }, pos + 2, nil
	case "HEADER":
		field, value, next, err := searchKeyStringArgs(tokens, pos, 2)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate(field, value), next, nil
	case "SUBJECT":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("subject", value), next, nil
	case "FROM":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("from", value), next, nil
	case "TO":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("to", value), next, nil
	case "CC", "BCC":
		// Not modeled by Message -- never matches, rather than erroring,
		// since this harness's tests never exercise these fields.
		_, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return func(Message) bool { return false }, next, nil
	case "BODY":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return bodySearchPredicate(value), next, nil
	case "TEXT":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return textSearchPredicate(value), next, nil
	case "ALL":
		return func(Message) bool { return true }, pos + 1, nil
	default:
		return nil, pos, fmt.Errorf("Server: SEARCH: unsupported search key %q", tok.text)
	}
}

// parseParenGroup expects tokens[pos] == "(", parses the sequence of search
// keys up to (and consuming) the matching ")", and returns the combined
// predicate.
// hasFlag reports whether m carries flag, compared without case as IMAP does.
func hasFlag(m Message, flag string) bool {
	for _, f := range m.Flags {
		if strings.EqualFold(f, flag) {
			return true
		}
	}
	return false
}

func parseParenGroup(tokens []searchToken, pos int) (searchPredicate, int, error) {
	if pos >= len(tokens) || tokens[pos].quoted || tokens[pos].text != "(" {
		return nil, pos, fmt.Errorf("Server: SEARCH: expected '(' at position %d", pos)
	}
	inner, next, err := parseSearchKeySeq(tokens, pos+1)
	if err != nil {
		return nil, pos, err
	}
	if next >= len(tokens) || tokens[next].quoted || tokens[next].text != ")" {
		return nil, pos, fmt.Errorf("Server: SEARCH: expected ')' at position %d", next)
	}
	return inner, next + 1, nil
}

// searchKeyStringArg reads a single string-valued argument (e.g. SUBJECT's
// value) following tokens[pos] (the keyword itself).
func searchKeyStringArg(tokens []searchToken, pos int) (value string, next int, err error) {
	if pos+1 >= len(tokens) {
		return "", pos, fmt.Errorf("Server: SEARCH: %q: missing value", tokens[pos].text)
	}
	return tokens[pos+1].text, pos + 2, nil
}

// searchKeyStringArgs reads n string-valued arguments following tokens[pos]
// (the keyword itself, e.g. HEADER's field then value), returning the first
// two as field/value (only HEADER uses n == 2 today).
func searchKeyStringArgs(tokens []searchToken, pos, n int) (field, value string, next int, err error) {
	if pos+n >= len(tokens) {
		return "", "", pos, fmt.Errorf("Server: SEARCH: %q: missing arguments", tokens[pos].text)
	}
	return tokens[pos+1].text, tokens[pos+2].text, pos + 1 + n, nil
}

// headerSearchPredicate matches a case-insensitive substring of value
// against the named header field on a Message. Only subject/from/to are
// modeled (Message's fields); any other field name never matches.
func headerSearchPredicate(field, value string) searchPredicate {
	field = strings.ToLower(strings.TrimSpace(field))
	needle := strings.ToLower(value)
	return func(m Message) bool {
		switch field {
		case "subject":
			return strings.Contains(strings.ToLower(m.Subject), needle)
		case "from":
			return searchAddressListContainsFold(m.From, needle)
		case "to":
			return searchAddressListContainsFold(m.To, needle)
		case "message-id":
			// The header carries the angle brackets MessageID leaves out.
			return strings.Contains(strings.ToLower("<"+m.MessageID+">"), needle)
		case "content-type":
			return strings.Contains(strings.ToLower(m.ContentType), needle)
		default:
			return false
		}
	}
}

// bodySearchPredicate matches a case-insensitive substring of value against
// a Message's Body.
func bodySearchPredicate(value string) searchPredicate {
	needle := strings.ToLower(value)
	return func(m Message) bool {
		return strings.Contains(strings.ToLower(m.Body), needle)
	}
}

// textSearchPredicate matches a case-insensitive substring of value against
// a Message's Subject, From, To, or Body (the full-message TEXT key).
func textSearchPredicate(value string) searchPredicate {
	needle := strings.ToLower(value)
	return func(m Message) bool {
		if strings.Contains(strings.ToLower(m.Subject), needle) {
			return true
		}
		if strings.Contains(strings.ToLower(m.Body), needle) {
			return true
		}
		if searchAddressListContainsFold(m.From, needle) {
			return true
		}
		if searchAddressListContainsFold(m.To, needle) {
			return true
		}
		return false
	}
}

// searchAddressListContainsFold reports whether any entry of addrs contains
// needle as a case-insensitive substring (needle is already lowercased).
func searchAddressListContainsFold(addrs []string, needle string) bool {
	for _, a := range addrs {
		if strings.Contains(strings.ToLower(a), needle) {
			return true
		}
	}
	return false
}
