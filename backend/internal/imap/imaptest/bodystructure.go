package imaptest

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/mail"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// bodyStructure renders body's MIME tree as an IMAP BODYSTRUCTURE (extended)
// or BODY (not extended) value, RFC 3501 §7.4.2, the way a typical server
// does: types and parameter names upper-cased, parameter values passed
// through as written (RFC 2231 "name*" parameters and RFC 2047 encoded words
// are not decoded, so the client's decoding is what tests exercise), sizes
// the encoded byte counts of each part's body.
//
// A body that can't be parsed as MIME is described as one text/plain part,
// as servers do for malformed mail.
func bodyStructure(body string, extended bool) string {
	br := bufio.NewReader(strings.NewReader(body))
	header, err := textproto.ReadHeader(br)
	if err != nil {
		return singlePartStructure(textproto.Header{}, []byte(body), extended)
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		return singlePartStructure(textproto.Header{}, []byte(body), extended)
	}
	return entityStructure(header, rest, extended)
}

// entityStructure describes one entity (header + body bytes).
func entityStructure(header textproto.Header, body []byte, extended bool) string {
	mediaType, params := splitHeaderParams(headerValue(header, "Content-Type"))
	if mediaType == "" {
		mediaType = "text/plain"
	}
	if strings.HasPrefix(strings.ToLower(mediaType), "multipart/") {
		if s, ok := multipartStructure(mediaType, params, header, body, extended); ok {
			return s
		}
	}
	return singlePartStructure(header, body, extended)
}

// multipartStructure describes a multipart entity; ok is false when it has
// no boundary or no parts (the caller then treats it as a single part).
func multipartStructure(mediaType string, params [][2]string, header textproto.Header, body []byte, extended bool) (string, bool) {
	boundary := paramLookup(params, "boundary")
	if boundary == "" {
		return "", false
	}
	mr := textproto.NewMultipartReader(bytes.NewReader(body), boundary)
	var children []string
	for {
		part, err := mr.NextPart()
		if err != nil {
			// io.EOF ends the parts; anything else is a malformed body,
			// described up to where it broke.
			break
		}
		partBody, err := io.ReadAll(part)
		if err != nil {
			break
		}
		children = append(children, entityStructure(part.Header, partBody, extended))
	}
	if len(children) == 0 {
		return "", false
	}

	_, subtype, _ := strings.Cut(mediaType, "/")
	var b strings.Builder
	b.WriteString("(")
	b.WriteString(strings.Join(children, ""))
	b.WriteString(" ")
	b.WriteString(imapString(strings.ToUpper(subtype)))
	if extended {
		b.WriteString(" ")
		b.WriteString(formatParams(params))
		b.WriteString(" ")
		b.WriteString(formatDisposition(headerValue(header, "Content-Disposition")))
		b.WriteString(" NIL NIL")
	}
	b.WriteString(")")
	return b.String(), true
}

// singlePartStructure describes a non-multipart entity.
func singlePartStructure(header textproto.Header, body []byte, extended bool) string {
	mediaType, params := splitHeaderParams(headerValue(header, "Content-Type"))
	if mediaType == "" || !strings.Contains(mediaType, "/") {
		mediaType = "text/plain"
		params = [][2]string{{"charset", "us-ascii"}}
	}
	typ, subtype, _ := strings.Cut(mediaType, "/")
	encoding := strings.ToUpper(headerValue(header, "Content-Transfer-Encoding"))
	if encoding == "" {
		encoding = "7BIT"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "(%s %s %s %s %s %s %d",
		imapString(strings.ToUpper(typ)), imapString(strings.ToUpper(subtype)),
		formatParams(params),
		imapNString(headerValue(header, "Content-Id")),
		imapNString(headerValue(header, "Content-Description")),
		imapString(encoding), len(body))

	lines := bytes.Count(body, []byte("\n"))
	switch {
	case strings.EqualFold(mediaType, "message/rfc822"):
		br := bufio.NewReader(bytes.NewReader(body))
		childHeader, err := textproto.ReadHeader(br)
		childBody, rerr := io.ReadAll(br)
		if err != nil || rerr != nil {
			childHeader, childBody = textproto.Header{}, body
		}
		fmt.Fprintf(&b, " %s %s %d", headerEnvelope(childHeader), entityStructure(childHeader, childBody, extended), lines)
	case strings.EqualFold(typ, "text"):
		fmt.Fprintf(&b, " %d", lines)
	}

	if extended {
		b.WriteString(" NIL ")
		b.WriteString(formatDisposition(headerValue(header, "Content-Disposition")))
		b.WriteString(" NIL NIL")
	}
	b.WriteString(")")
	return b.String()
}

// headerEnvelope renders an embedded message's ENVELOPE from its header,
// values passed through undecoded as servers do.
func headerEnvelope(h textproto.Header) string {
	addrs := func(name string) string {
		v := headerValue(h, name)
		if v == "" {
			return "NIL"
		}
		list, err := mail.ParseAddressList(v)
		if err != nil || len(list) == 0 {
			return "NIL"
		}
		var b strings.Builder
		b.WriteString("(")
		for _, a := range list {
			mailbox, host, _ := strings.Cut(a.Address, "@")
			fmt.Fprintf(&b, "(%s NIL %s %s)", imapNString(a.Name), imapString(mailbox), imapString(host))
		}
		b.WriteString(")")
		return b.String()
	}
	from := addrs("From")
	return fmt.Sprintf("(%s %s %s %s %s %s %s NIL %s %s)",
		imapNString(headerValue(h, "Date")), imapNString(headerValue(h, "Subject")),
		from, from, from, addrs("To"), addrs("Cc"),
		imapNString(headerValue(h, "In-Reply-To")), imapNString(headerValue(h, "Message-Id")))
}

// headerValue is h's first value for name, unfolded and trimmed.
func headerValue(h textproto.Header, name string) string {
	v := h.Get(name)
	v = strings.ReplaceAll(v, "\r\n", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

// splitHeaderParams splits a Content-Type or Content-Disposition value into
// its value and its parameters, in order, with quoted values unquoted and
// nothing else decoded.
func splitHeaderParams(v string) (string, [][2]string) {
	var fields []string
	var cur strings.Builder
	inQuote, escaped := false, false
	for _, r := range v {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case inQuote && r == '\\':
			cur.WriteRune(r)
			escaped = true
		case r == '"':
			cur.WriteRune(r)
			inQuote = !inQuote
		case r == ';' && !inQuote:
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	fields = append(fields, cur.String())

	value := strings.ToLower(strings.TrimSpace(fields[0]))
	var params [][2]string
	for _, f := range fields[1:] {
		k, val, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = unescapeQuoted(val[1 : len(val)-1])
		}
		if k != "" {
			params = append(params, [2]string{k, val})
		}
	}
	return value, params
}

// paramLookup returns the value of the parameter named name
// (case-insensitive), or "".
func paramLookup(params [][2]string, name string) string {
	for _, p := range params {
		if strings.EqualFold(p[0], name) {
			return p[1]
		}
	}
	return ""
}

// formatParams renders a body-fld-param list, names upper-cased.
func formatParams(params [][2]string) string {
	if len(params) == 0 {
		return "NIL"
	}
	parts := make([]string, 0, len(params))
	for _, p := range params {
		parts = append(parts, imapString(strings.ToUpper(p[0]))+" "+imapString(p[1]))
	}
	return "(" + strings.Join(parts, " ") + ")"
}

// formatDisposition renders a body-fld-dsp from a Content-Disposition
// header value, or NIL when there is none.
func formatDisposition(v string) string {
	value, params := splitHeaderParams(v)
	if value == "" {
		return "NIL"
	}
	return "(" + imapString(strings.ToUpper(value)) + " " + formatParams(params) + ")"
}

// imapString renders s as an IMAP quoted string, or as a literal when it
// holds characters a quoted string can't (8-bit, CR, LF).
func imapString(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || c == '\r' || c == '\n' || c == 0 {
			return fmt.Sprintf("{%d}\r\n%s", len(s), s)
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// imapNString is imapString, or NIL for "".
func imapNString(s string) string {
	if s == "" {
		return "NIL"
	}
	return imapString(s)
}

// entity is one MIME entity: its header and its body bytes.
type entity struct {
	header textproto.Header
	body   []byte
}

// parseEntity splits raw into header and body; raw that has no header is
// all body, as bodyStructure treats it.
func parseEntity(raw []byte) entity {
	br := bufio.NewReader(bytes.NewReader(raw))
	header, err := textproto.ReadHeader(br)
	if err != nil {
		return entity{body: raw}
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		return entity{body: raw}
	}
	return entity{header: header, body: rest}
}

// mediaType is e's lower-cased Content-Type value, text/plain when absent.
func (e entity) mediaType() string {
	mediaType, _ := splitHeaderParams(headerValue(e.header, "Content-Type"))
	if mediaType == "" {
		return "text/plain"
	}
	return mediaType
}

// children are a multipart entity's parts, nil for anything else.
func (e entity) children() []entity {
	mediaType, params := splitHeaderParams(headerValue(e.header, "Content-Type"))
	boundary := paramLookup(params, "boundary")
	if !strings.HasPrefix(mediaType, "multipart/") || boundary == "" {
		return nil
	}
	mr := textproto.NewMultipartReader(bytes.NewReader(e.body), boundary)
	var out []entity
	for {
		part, err := mr.NextPart()
		if err != nil {
			return out // io.EOF, or a malformed body read up to where it broke
		}
		body, err := io.ReadAll(part)
		if err != nil {
			return out
		}
		out = append(out, entity{header: part.Header, body: body})
	}
}

// sectionBytes is the content of body's section at path (IMAP part
// numbers, RFC 3501 §6.4.5): a multipart's n-th child, part 1 of a
// non-multipart message being its body, and an embedded message/rfc822
// part numbered like a message of its own. The content is the part's body
// as stored, transfer encoding included; for a message/rfc822 part that is
// the whole embedded message. nil when body has no such part.
func sectionBytes(body string, path []int) []byte {
	cur := parseEntity([]byte(body))
	for depth, n := range path {
		if depth > 0 && cur.mediaType() == "message/rfc822" {
			cur = parseEntity(cur.body)
		}
		children := cur.children()
		switch {
		case children != nil:
			if n < 1 || n > len(children) {
				return nil
			}
			cur = children[n-1]
		case n == 1:
			// A non-multipart entity's only part is itself.
		default:
			return nil
		}
	}
	return cur.body
}
