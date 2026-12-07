package compose

import (
	"regexp"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/i18n"
)

// The rules for a reply or forward written on the server, for the drafts an
// assistant writes. The app's compose follows the same rules in the
// frontend; the compose contract's vectors pin both.

// Original is the message replied to or forwarded: its headers as the
// structure reads them (decoded, "" when absent) and its text.
type Original struct {
	From, To, Cc, ReplyTo string
	Subject, Date         string
	MessageID, References string
	Text                  string
}

// Address is one mailbox of an address header; Name is "" when it had none.
type Address struct {
	Name  string
	Email string
}

// String is the address as a header writes it: "Name <email>", the name
// quoted when it holds specials, or the bare address without a name.
func (a Address) String() string {
	name := strings.TrimSpace(a.Name)
	if name == "" || strings.EqualFold(name, a.Email) {
		return a.Email
	}
	if strings.ContainsAny(name, `()<>[]:;@\,."`) {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name + " <" + a.Email + ">"
}

// segment is one comma-separated piece of an address list.
type segment struct {
	text     string
	comments []string
}

// splitSegments splits an address list at top-level commas, outside
// quotes, angle brackets and comments. A group ("Team: a@x, b@x;") yields
// its members; its name is dropped.
func splitSegments(header string) []segment {
	var (
		out      []segment
		text     strings.Builder
		comment  strings.Builder
		comments []string
		inQuote  bool
		angle    int
		paren    int
	)
	flush := func() {
		out = append(out, segment{text: text.String(), comments: comments})
		text.Reset()
		comments = nil
	}
	rs := []rune(header)
	for i := 0; i < len(rs); i++ {
		ch := rs[i]
		if paren > 0 {
			switch {
			case ch == '\\' && i+1 < len(rs):
				i++
				comment.WriteRune(rs[i])
			case ch == '(':
				paren++
				comment.WriteRune(ch)
			case ch == ')':
				paren--
				if paren == 0 {
					comments = append(comments, strings.TrimSpace(comment.String()))
					comment.Reset()
					text.WriteByte(' ')
				} else {
					comment.WriteRune(ch)
				}
			default:
				comment.WriteRune(ch)
			}
			continue
		}
		if inQuote {
			text.WriteRune(ch)
			if ch == '\\' && i+1 < len(rs) {
				i++
				text.WriteRune(rs[i])
			} else if ch == '"' {
				inQuote = false
			}
			continue
		}
		switch {
		case ch == '"':
			inQuote = true
			text.WriteRune(ch)
		case ch == '(':
			paren = 1
		case ch == '<':
			angle++
			text.WriteRune(ch)
		case ch == '>':
			if angle > 0 {
				angle--
			}
			text.WriteRune(ch)
		case angle == 0 && (ch == ',' || ch == ';'):
			flush()
		case angle == 0 && ch == ':':
			// A group starts: what came before is its name.
			text.Reset()
			comments = nil
		default:
			text.WriteRune(ch)
		}
	}
	flush()
	return out
}

var (
	spaceRun     = regexp.MustCompile(`\s+`)
	angledAddr   = regexp.MustCompile(`<([^<>]*)>`)
	addressChars = regexp.MustCompile(`[<>@]`)
)

// unquote removes a display name's surrounding quotes and backslash escapes.
func unquote(name string) string {
	var b strings.Builder
	rs := []rune(name)
	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] == '\\' && i+1 < len(rs):
			i++
			b.WriteRune(rs[i])
		case rs[i] != '"':
			b.WriteRune(rs[i])
		}
	}
	return strings.TrimSpace(spaceRun.ReplaceAllString(b.String(), " "))
}

func segmentAddress(s segment) (Address, bool) {
	firstComment := ""
	if len(s.comments) > 0 {
		firstComment = s.comments[0]
	}
	if loc := angledAddr.FindStringSubmatchIndex(s.text); loc != nil {
		email := strings.TrimSpace(s.text[loc[2]:loc[3]])
		if !strings.Contains(email, "@") {
			return Address{}, false
		}
		name := unquote(s.text[:loc[0]])
		if name == "" {
			name = firstComment
		}
		return Address{Name: name, Email: email}, true
	}
	email := strings.TrimSpace(s.text)
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n") {
		return Address{}, false
	}
	return Address{Name: firstComment, Email: unquote(email)}, true
}

// ParseAddressList reads the mailboxes of a decoded address header (From,
// To, Cc, Reply-To). Quoted names may hold commas, and a group gives its
// members. The header is already decoded, so an encoded name with a comma
// arrives unquoted ("Doe, Alice <alice@example.com>"): a piece without an
// address is joined to the next one rather than dropped.
func ParseAddressList(header string) []Address {
	var out []Address
	var carry *segment
	for _, s := range splitSegments(header) {
		merged := s
		if carry != nil {
			merged = segment{text: carry.text + "," + s.text, comments: append(append([]string(nil), carry.comments...), s.comments...)}
		}
		if strings.TrimSpace(merged.text) == "" && len(merged.comments) == 0 {
			carry = nil
			continue
		}
		if a, ok := segmentAddress(merged); ok {
			out = append(out, a)
			carry = nil
		} else if addressChars.MatchString(merged.text) {
			carry = nil
		} else {
			carry = &merged
		}
	}
	return out
}

// ReplyMode is which recipients a reply goes to.
type ReplyMode int

const (
	// ReplySender answers the sender (or Reply-To).
	ReplySender ReplyMode = iota
	// ReplyAll adds the original's other recipients as Cc.
	ReplyAll
)

func addressKey(a Address) string { return strings.ToLower(strings.TrimSpace(a.Email)) }

func dedupe(as []Address, exclude map[string]bool) []Address {
	seen := make(map[string]bool, len(exclude)+len(as))
	for k := range exclude {
		seen[k] = true
	}
	var out []Address
	for _, a := range as {
		k := addressKey(a)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	return out
}

// ReplyRecipients is To and Cc for a reply to o. A reply goes to every
// Reply-To address, else From; to the original To when From is one of own.
// Reply all adds the original To and Cc (only Cc for one's own mail) as Cc.
// Own addresses never appear and nobody appears twice, ignoring case,
// except that a reply whose only recipient is oneself goes to oneself.
func ReplyRecipients(o Original, mode ReplyMode, own []string) (to, cc []Address) {
	ownKeys := make(map[string]bool, len(own))
	for _, a := range own {
		ownKeys[strings.ToLower(strings.TrimSpace(a))] = true
	}
	from := ParseAddressList(o.From)
	fromOwn := false
	for _, a := range from {
		if ownKeys[addressKey(a)] {
			fromOwn = true
		}
	}
	replyTo := ParseAddressList(o.ReplyTo)
	origTo := ParseAddressList(o.To)
	origCc := ParseAddressList(o.Cc)

	base := from
	switch {
	case fromOwn:
		base = origTo
	case len(replyTo) > 0:
		base = replyTo
	}
	to = dedupe(base, ownKeys)
	if len(to) == 0 && len(base) > 0 {
		to = base[:1]
	}
	if mode == ReplySender {
		return to, nil
	}
	exclude := make(map[string]bool, len(ownKeys)+len(to))
	for k := range ownKeys {
		exclude[k] = true
	}
	for _, a := range to {
		exclude[addressKey(a)] = true
	}
	others := append(append([]Address(nil), origTo...), origCc...)
	if fromOwn {
		others = origCc
	}
	return to, dedupe(others, exclude)
}

// A subject prefix: the word, an optional counter ("Re[2]"), the colon.
var (
	replyPrefix   = regexp.MustCompile(`(?i)^(?:re|aw|sv|vs|antw|rif|r)\s*(?:\[\d+\])?\s*:`)
	forwardPrefix = regexp.MustCompile(`(?i)^(?:fwd|fw|wg)\s*(?:\[\d+\])?\s*:`)
)

// ReplySubject is "Re: s", unless s already starts with a reply prefix in
// one of the common languages.
func ReplySubject(s string) string {
	s = strings.TrimSpace(s)
	if replyPrefix.MatchString(s) {
		return s
	}
	return "Re: " + s
}

// ForwardSubject is "Fwd: s", unless s already starts with a forward
// prefix; "Re: s" becomes "Fwd: Re: s".
func ForwardSubject(s string) string {
	s = strings.TrimSpace(s)
	if forwardPrefix.MatchString(s) {
		return s
	}
	return "Fwd: " + s
}

var messageIDPattern = regexp.MustCompile(`<[^<>\s@]+@[^<>\s]+>`)

// firstMessageID is the first message-id in a header value; a bare
// "local@domain" gets its brackets.
func firstMessageID(v string) string {
	if id := messageIDPattern.FindString(v); id != "" {
		return id
	}
	bare := strings.TrimSpace(v)
	if bare != "" && MessageIDProblem("<"+bare+">") == "" {
		return "<" + bare + ">"
	}
	return ""
}

// ReplyReferences is In-Reply-To and References for a reply to or forward
// of a message with these References and Message-Id headers: its
// References followed by its Message-Id, trimmed to the first and the last
// ten. Both are empty when it has no usable Message-Id. Ids the headers
// can't carry are left out.
func ReplyReferences(references, messageID string) (inReplyTo string, refs []string) {
	id := firstMessageID(messageID)
	if id == "" || MessageIDProblem(id) != "" {
		return "", nil
	}
	for _, r := range messageIDPattern.FindAllString(references, -1) {
		if r != id && MessageIDProblem(r) == "" {
			refs = append(refs, r)
		}
	}
	return id, TrimReferences(append(refs, id))
}

// withSignature is the written text followed by the signature's text under
// the "-- " separator, when there is one.
func withSignature(written, signature string) string {
	if strings.TrimSpace(signature) == "" {
		return written
	}
	return written + "\n\n-- \n" + signature
}

// originalText is the original's text with its line ends as "\n" and no
// final line end; trailing spaces on each line stay.
func originalText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.TrimRight(text, "\n")
}

// quote marks every line of text as quoted: "> line", ">" for a blank one
// and ">>" in front of a line already quoted.
func quote(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case l == "":
			lines[i] = ">"
		case strings.HasPrefix(l, ">"):
			lines[i] = ">" + l
		default:
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

// senderName is the sender's display name, else address, else the header
// as written.
func senderName(lang, from string) string {
	if as := ParseAddressList(from); len(as) > 0 {
		if as[0].Name != "" {
			return as[0].Name
		}
		return as[0].Email
	}
	if from = strings.TrimSpace(from); from != "" {
		return from
	}
	return i18n.T(lang, "compose.reply.unknownSender", nil)
}

// NewBody is the plain-text body of a new message: the written text and
// the signature.
func NewBody(written, signature string) string {
	return withSignature(written, signature)
}

// ReplyBody is the plain-text body of a reply: the written text, the
// signature, then "On <date>, <name> wrote:" in lang and the original
// quoted. The date is the Date header as the original carries it.
func ReplyBody(lang, written, signature string, o Original) string {
	name := senderName(lang, o.From)
	attribution := i18n.T(lang, "compose.reply.attributionNoDate", map[string]any{"name": name})
	if date := strings.TrimSpace(o.Date); date != "" {
		attribution = i18n.T(lang, "compose.reply.attribution", map[string]any{"date": date, "name": name})
	}
	return withSignature(written, signature) + "\n\n" + attribution + "\n" + quote(originalText(o.Text))
}

// ForwardBody is the plain-text body of a forward: the written text, the
// signature, then the forwarded message's header lines in lang and its
// text. Absent headers are left out.
func ForwardBody(lang, written, signature string, o Original) string {
	lines := []string{i18n.T(lang, "compose.forward.header", nil)}
	for _, h := range []struct{ key, value string }{
		{"compose.forward.from", o.From},
		{"compose.forward.date", o.Date},
		{"compose.forward.subject", o.Subject},
		{"compose.forward.to", o.To},
		{"compose.forward.cc", o.Cc},
	} {
		if v := strings.TrimSpace(h.value); v != "" {
			lines = append(lines, i18n.T(lang, h.key, map[string]any{"value": v}))
		}
	}
	return withSignature(written, signature) + "\n\n" + strings.Join(lines, "\n") + "\n\n" + originalText(o.Text)
}
