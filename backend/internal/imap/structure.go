package imap

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

// MessageStructure is one message's headers and MIME parts, the body of
// GET .../messages/{uid}/structure.
type MessageStructure struct {
	Headers MessageHeaders
	// ServerVerdict is the receiving server's Authentication-Results: the first one, and only when a
	// Received comes before it. A sender can't write above the server's own Received line, so anything
	// they forge never lands here. Empty for mail without one, such as mail between two mailboxes.
	ServerVerdict string
	// Size is the message's RFC822.SIZE.
	Size int64
	// Text and HTML are the paths of the parts to show, "" when there is
	// none.
	Text string
	HTML string
	// Parts are the message's non-container parts in BODYSTRUCTURE order.
	Parts []MessagePart
}

// MessageHeaders are the decoded (RFC 2047, UTF-8) top-level header
// values; "" when the header is absent.
type MessageHeaders struct {
	From       string
	To         string
	Cc         string
	Subject    string
	Date       string
	MessageID  string
	InReplyTo  string
	References string
	ReplyTo    string
	// Bcc is only ever present on stored copies (drafts, Sent), never on
	// delivered mail; a reopened draft needs it.
	Bcc string
}

// MessagePart is one non-container MIME part.
type MessagePart struct {
	// Path is the IMAP part number, e.g. "1" or "2.1".
	Path string
	// Type is the lower-cased media type, e.g. "text/plain".
	Type string
	// Charset is the lower-cased charset parameter, "" when absent.
	Charset string
	// Size is the encoded size the server reports.
	Size uint32
	// Disposition is the lower-cased Content-Disposition value, "" when
	// absent.
	Disposition string
	// Filename is the decoded (RFC 2047/2231) file name, "" when absent;
	// a message/rfc822 part without one gets its subject + ".eml".
	Filename string
	// ContentID is the Content-ID without its angle brackets.
	ContentID string
	Role      PartRole
}

// PartRole is how a part is presented.
type PartRole string

const (
	// PartRoleText is the plain-text body to show.
	PartRoleText PartRole = "text"
	// PartRoleHTML is the HTML body to show.
	PartRoleHTML PartRole = "html"
	// PartRoleInline is an image shown inside the body.
	PartRoleInline PartRole = "inline"
	// PartRoleAttachment is everything else.
	PartRoleAttachment PartRole = "attachment"
)

// FetchStructure returns uid's structure from one FETCH of BODYSTRUCTURE,
// RFC822.SIZE and BODY.PEEK[HEADER]: never sets \Seen. A non-zero
// uidValidity is checked like SetFlags' (ErrUIDValidityChanged); a missing
// UID is ErrNotFound.
func (s *Session) FetchStructure(ctx context.Context, folder string, uid, uidValidity uint32) (MessageStructure, error) {
	if err := ctx.Err(); err != nil {
		return MessageStructure{}, err
	}
	if selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity); selectErr != nil {
		return MessageStructure{}, fmt.Errorf("imap: fetch structure: select %q: %w", folder, selectErr)
	} else if staleErr != nil {
		return MessageStructure{}, fmt.Errorf("imap: fetch structure: %w", staleErr)
	}

	var set imap.UIDSet
	set.AddNum(imap.UID(uid))
	options := &imap.FetchOptions{
		UID:           true,
		RFC822Size:    true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection: []*imap.FetchItemBodySection{
			{Specifier: imap.PartSpecifierHeader, Peek: true},
		},
	}

	var buffers []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(set, options).Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return MessageStructure{}, fmt.Errorf("imap: fetch structure %q: %w", folder, err)
		}
		s.logger().Error("imap: fetch structure: FETCH failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "error", err)
		return MessageStructure{}, fmt.Errorf("imap: fetch structure %q: %w", folder, &ErrUnavailable{Err: err})
	}

	for _, b := range buffers {
		if uint32(b.UID) == uid {
			return buildStructure(b), nil
		}
	}
	return MessageStructure{}, fmt.Errorf("imap: fetch structure: %w", &ErrNotFound{Folder: folder, UID: uid})
}

// buildStructure maps one FETCH response into a MessageStructure.
func buildStructure(b *imapclient.FetchMessageBuffer) MessageStructure {
	var header []byte
	for _, section := range b.BodySection {
		if section.Section != nil && section.Section.Specifier == imap.PartSpecifierHeader && len(section.Section.Part) == 0 {
			header = section.Bytes
		}
	}

	out := MessageStructure{
		Headers:       parseMessageHeaders(header),
		ServerVerdict: serverVerdict(header),
		Size:          b.RFC822Size,
		Parts:         []MessagePart{},
	}
	parts, text, html := classifyParts(b.BodyStructure)
	out.Text, out.HTML = text, html
	for _, p := range parts {
		out.Parts = append(out.Parts, p.describe())
	}
	return out
}

// classifiedPart is one non-container part with its role.
type classifiedPart struct {
	path string
	part *imap.BodyStructureSinglePart
	role PartRole
}

// describe renders p for MessageStructure.Parts.
func (p classifiedPart) describe() MessagePart {
	sp := p.part
	out := MessagePart{
		Path:      p.path,
		Type:      sp.MediaType(),
		Charset:   strings.ToLower(strings.TrimSpace(paramValue(sp.Params, "charset"))),
		Size:      sp.Size,
		Filename:  partFilename(sp),
		ContentID: contentID(sp),
		Role:      p.role,
	}
	if disp := sp.Disposition(); disp != nil {
		out.Disposition = strings.ToLower(strings.TrimSpace(disp.Value))
	}
	if out.Filename == "" && isMessagePart(sp) && sp.MessageRFC822 != nil && sp.MessageRFC822.Envelope != nil {
		if subject := strings.TrimSpace(decodeWords(sp.MessageRFC822.Envelope.Subject)); subject != "" {
			out.Filename = subject + ".eml"
		}
	}
	return out
}

// classifyParts lists bs's non-container parts (DFS order, IMAP part
// paths; an embedded message is one part, not descended into) with each
// one's role, and the paths of the text and HTML bodies to show.
func classifyParts(bs imap.BodyStructure) (parts []classifiedPart, text, html string) {
	if bs == nil {
		return nil, "", ""
	}
	bs = typed(bs)
	text, html = chooseBodies(bs, "")
	var walk func(bs imap.BodyStructure, path string, inRelated, inAlternative bool)
	walk = func(bs imap.BodyStructure, path string, inRelated, inAlternative bool) {
		switch b := bs.(type) {
		case *imap.BodyStructureSinglePart:
			if path == "" {
				path = "1"
			}
			parts = append(parts, classifiedPart{path: path, part: b, role: partRole(b, path, inRelated, inAlternative, text, html)})
		case *imap.BodyStructureMultiPart:
			related := inRelated || strings.EqualFold(b.Subtype, "related")
			alternative := strings.EqualFold(b.Subtype, "alternative")
			for i, child := range b.Children {
				walk(child, childPath(path, i), related, alternative)
			}
		}
	}
	walk(bs, "", false, false)
	return parts, text, html
}

// typed returns bs with every part that has no Content-Type read as
// text/plain, the type RFC 2045 gives it. Some servers (mox) report such a
// part with an empty type, which made it an unnamed, empty "attachment":
// Microsoft's DMARC reports open their multipart/alternative with one.
// The parts are copied, so the fetched structure is left as it came.
func typed(bs imap.BodyStructure) imap.BodyStructure {
	switch b := bs.(type) {
	case *imap.BodyStructureSinglePart:
		if strings.TrimSpace(b.Type) != "" {
			return b
		}
		c := *b
		c.Type, c.Subtype = "text", "plain"
		return &c
	case *imap.BodyStructureMultiPart:
		c := *b
		c.Children = make([]imap.BodyStructure, len(b.Children))
		for i, child := range b.Children {
			c.Children[i] = typed(child)
		}
		return &c
	}
	return bs
}

// partRole is the one rule deciding how a part is presented, used by the
// structure route and by the list's attachment indicator (hasAttachment),
// so the two never disagree:
//
//   - the chosen text and HTML bodies are text and html;
//   - another plain-text or HTML alternative of the body (one not chosen,
//     an empty one say) is text or html too: it's the body in another
//     form, never a file;
//   - an image with a Content-ID inside multipart/related is inline (an
//     embedded cid: image, whatever its disposition says: Outlook marks
//     them attachment);
//   - an image with disposition inline and no file name is inline (a
//     pasted image);
//   - everything else is an attachment.
func partRole(sp *imap.BodyStructureSinglePart, path string, inRelated, inAlternative bool, text, html string) PartRole {
	switch {
	case path == text:
		return PartRoleText
	case path == html:
		return PartRoleHTML
	}
	if inAlternative && partFilename(sp) == "" {
		switch sp.MediaType() {
		case "text/plain":
			return PartRoleText
		case "text/html":
			return PartRoleHTML
		}
	}
	if !strings.EqualFold(sp.Type, "image") {
		return PartRoleAttachment
	}
	if inRelated && contentID(sp) != "" {
		return PartRoleInline
	}
	if disp := sp.Disposition(); disp != nil && strings.EqualFold(strings.TrimSpace(disp.Value), "inline") && partFilename(sp) == "" {
		return PartRoleInline
	}
	return PartRoleAttachment
}

// chooseBodies returns the paths of the text/plain and text/html parts to
// show for bs at path ("" for the message itself):
//
//   - multipart/alternative: the first non-empty plain text and the last
//     HTML among its alternatives (RFC 2046 puts the preferred one last);
//   - multipart/related: its root's bodies (the part the start parameter
//     names, else the first);
//   - any other multipart: the bodies of its first child that has one;
//   - a single part: itself, if it's text/plain or text/html and not
//     marked as an attachment.
func chooseBodies(bs imap.BodyStructure, path string) (text, html string) {
	switch b := bs.(type) {
	case *imap.BodyStructureSinglePart:
		if path == "" {
			path = "1"
		}
		if disp := b.Disposition(); disp != nil && strings.EqualFold(strings.TrimSpace(disp.Value), "attachment") {
			return "", ""
		}
		switch b.MediaType() {
		case "text/plain":
			return path, ""
		case "text/html":
			return "", path
		}
		return "", ""
	case *imap.BodyStructureMultiPart:
		switch strings.ToLower(b.Subtype) {
		case "alternative":
			for i, child := range b.Children {
				t, h := chooseBodies(child, childPath(path, i))
				// An empty plain-text alternative has nothing to show, and the
				// preview would be blank: the HTML is the body then.
				if sp, single := child.(*imap.BodyStructureSinglePart); single && sp.Size == 0 {
					t = ""
				}
				if text == "" {
					text = t
				}
				if h != "" {
					html = h
				}
			}
			return text, html
		case "related":
			if len(b.Children) == 0 {
				return "", ""
			}
			root := relatedRoot(b)
			return chooseBodies(b.Children[root], childPath(path, root))
		default:
			for i, child := range b.Children {
				if t, h := chooseBodies(child, childPath(path, i)); t != "" || h != "" {
					return t, h
				}
			}
		}
	}
	return "", ""
}

// relatedRoot is the index of a multipart/related's root part: the child
// whose Content-ID the start parameter names, else the first (RFC 2387).
func relatedRoot(b *imap.BodyStructureMultiPart) int {
	if b.Extended == nil {
		return 0
	}
	start := strings.Trim(strings.TrimSpace(b.Extended.Params["start"]), "<>")
	if start == "" {
		return 0
	}
	for i, child := range b.Children {
		if sp, ok := child.(*imap.BodyStructureSinglePart); ok && contentID(sp) == start {
			return i
		}
	}
	return 0
}

// childPath is the IMAP part path of the i-th (0-based) child of the
// multipart at parent ("" for the message itself).
func childPath(parent string, i int) string {
	n := strconv.Itoa(i + 1)
	if parent == "" {
		return n
	}
	return parent + "." + n
}

// contentID is sp's Content-ID without spaces and angle brackets.
func contentID(sp *imap.BodyStructureSinglePart) string {
	id := strings.TrimSpace(sp.ID)
	id = strings.TrimPrefix(id, "<")
	return strings.TrimSuffix(id, ">")
}

// isMessagePart reports whether sp is an embedded message.
func isMessagePart(sp *imap.BodyStructureSinglePart) bool {
	switch sp.MediaType() {
	case "message/rfc822", "message/global":
		return true
	}
	return false
}

// partFilename is sp's decoded file name: Content-Disposition's filename,
// else Content-Type's name; "" when neither is given.
func partFilename(sp *imap.BodyStructureSinglePart) string {
	if disp := sp.Disposition(); disp != nil {
		if name := paramValue(disp.Params, "filename"); name != "" {
			return name
		}
	}
	return paramValue(sp.Params, "name")
}

// paramValue is the decoded value of the parameter name in params (keys
// lower-cased, as go-imap gives them). Servers pass parameters through as
// written, so this decodes RFC 2231 forms (name*, name*0, name*0*, ...)
// itself, preferring them to a plain name=, and RFC 2047 encoded words in
// a plain value (go-imap only decodes those in charsets it knows).
func paramValue(params map[string]string, name string) string {
	if len(params) == 0 {
		return ""
	}
	if v, ok := params[name+"*"]; ok {
		return decodeExtValue(v)
	}
	if _, ok := params[name+"*0"]; ok {
		return decodeContinuations(params, name)
	}
	if _, ok := params[name+"*0*"]; ok {
		return decodeContinuations(params, name)
	}
	return strings.TrimSpace(decodeWords(params[name]))
}

// decodeContinuations joins RFC 2231 continuations name*0, name*1, ...
// (each optionally "*"-encoded; the first encoded one carries the charset)
// and decodes the result.
func decodeContinuations(params map[string]string, name string) string {
	var raw bytes.Buffer
	charsetName := ""
	for i := 0; ; i++ {
		key := name + "*" + strconv.Itoa(i)
		if v, ok := params[key+"*"]; ok {
			if i == 0 {
				var rest string
				charsetName, rest = splitExtValue(v)
				v = rest
			}
			raw.WriteString(percentDecode(v))
			continue
		}
		if v, ok := params[key]; ok {
			raw.WriteString(v)
			continue
		}
		break
	}
	return toUTF8(charsetName, raw.Bytes())
}

// decodeExtValue decodes an RFC 2231 extended value, "charset'lang'%XX..".
func decodeExtValue(v string) string {
	charsetName, rest := splitExtValue(v)
	return toUTF8(charsetName, []byte(percentDecode(rest)))
}

// splitExtValue splits "charset'lang'value" into the charset and value; a
// value without the two quotes has no charset.
func splitExtValue(v string) (charsetName, value string) {
	parts := strings.SplitN(v, "'", 3)
	if len(parts) != 3 {
		return "", v
	}
	return parts[0], parts[2]
}

// percentDecode undoes RFC 2231 %XX escapes; a malformed escape is kept as
// written.
func percentDecode(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// toUTF8 converts raw from charsetName to UTF-8. An empty or unknown
// charset keeps raw when it is valid UTF-8, else replaces the invalid
// bytes: the name is still shown, never dropped.
func toUTF8(charsetName string, raw []byte) string {
	charsetName = strings.TrimSpace(charsetName)
	if charsetName != "" && !strings.EqualFold(charsetName, "utf-8") && !strings.EqualFold(charsetName, "us-ascii") {
		if r, err := charset.Reader(charsetName, bytes.NewReader(raw)); err == nil {
			if converted, err := io.ReadAll(r); err == nil {
				return string(converted)
			}
		}
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

// wordDecoder decodes RFC 2047 encoded words in every charset go-message
// knows.
var wordDecoder = &mime.WordDecoder{CharsetReader: charset.Reader}

// decodeWords decodes RFC 2047 encoded words in s. A value that can't be
// decoded (an unknown charset, a malformed word) is shown as written, as
// mail clients do, rather than dropped.
func decodeWords(s string) string {
	if !strings.Contains(s, "=?") {
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	decoded, err := wordDecoder.DecodeHeader(s)
	if err != nil {
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	return strings.ToValidUTF8(decoded, "\uFFFD")
}

// parseMessageHeaders reads the headers MessageHeaders carries from a raw
// header block: unfolded (RFC 5322 §2.2.3), first occurrence of each,
// RFC 2047 decoded. Lines that aren't "name: value" are skipped, so a
// malformed header never hides the others.
func parseMessageHeaders(raw []byte) MessageHeaders {
	fields := map[string]string{}
	var name string
	var value strings.Builder
	flush := func() {
		if name != "" {
			if _, seen := fields[name]; !seen {
				fields[name] = strings.TrimSpace(value.String())
			}
		}
		name = ""
		value.Reset()
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if name != "" {
				value.WriteString(" ")
				value.WriteString(strings.TrimSpace(line))
			}
			continue
		}
		flush()
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.ContainsAny(k, " \t") {
			continue
		}
		name = strings.ToLower(k)
		value.WriteString(strings.TrimSpace(v))
	}
	flush()

	get := func(key string) string { return decodeWords(fields[key]) }
	return MessageHeaders{
		From:       get("from"),
		To:         get("to"),
		Cc:         get("cc"),
		Subject:    get("subject"),
		Date:       get("date"),
		MessageID:  get("message-id"),
		InReplyTo:  get("in-reply-to"),
		References: get("references"),
		ReplyTo:    get("reply-to"),
		Bcc:        get("bcc"),
	}
}

// serverVerdict returns the first Authentication-Results value in raw, if a Received comes before it.
func serverVerdict(raw []byte) string {
	received := false
	var name string
	var value strings.Builder
	finish := func() (string, bool) {
		if name == "authentication-results" {
			return strings.Join(strings.Fields(value.String()), " "), true
		}
		return "", false
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			value.WriteString(" " + strings.TrimSpace(line))
			continue
		}
		if verdict, done := finish(); done {
			if received {
				return verdict
			}
			return ""
		}
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			name = ""
			continue
		}
		name = strings.ToLower(strings.TrimSpace(key))
		value.Reset()
		value.WriteString(strings.TrimSpace(rest))
		if name == "received" {
			received = true
		}
	}
	if verdict, done := finish(); done && received {
		return verdict
	}
	return ""
}
