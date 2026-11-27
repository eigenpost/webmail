package schedule

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-message"
	// Registers the legacy charsets, so an encoded word in iso-2022-jp or
	// windows-1252 decodes instead of failing the whole header.
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
)

// dateLayout is RFC 5322's date-time, the same layout a normal send writes.
const dateLayout = "Mon, 02 Jan 2006 15:04:05 -0700"

// errMalformedHeader is a header block PrepareForSending can't split into
// fields. Sending it anyway could put a Bcc line on the wire, so it refuses.
var errMalformedHeader = errors.New("schedule: malformed message header")

// readHeader parses raw's header block. The body is never read.
func readHeader(raw []byte) (mail.Header, error) {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return mail.Header{}, fmt.Errorf("schedule: read header: %w", err)
	}
	return mail.Header{Header: message.Header{Header: h}}, nil
}

// Recipients returns the envelope recipients of a stored message: every
// address in its To, Cc and Bcc fields, in that order, once each. The stored
// message is the only place the recipients live, so they are read back from
// it at send time. Group syntax counts its members, and an empty group adds
// none. Domains are lower-cased because they are case-insensitive and the
// same person typed twice shouldn't get two copies; the local part is kept
// as written, since only the receiving server may decide what its case means.
// A message with no recipients returns an empty list and no error.
func Recipients(raw []byte) ([]string, error) {
	h, err := readHeader(raw)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := make(map[string]bool)
	for _, key := range []string{"To", "Cc", "Bcc"} {
		fields := h.FieldsByKey(key)
		for fields.Next() {
			value := fields.Value()
			if strings.TrimSpace(value) == "" {
				continue
			}
			addrs, err := mail.ParseAddressList(value)
			if err != nil {
				return nil, fmt.Errorf("schedule: parse %s: %w", key, err)
			}
			for _, a := range addrs {
				addr := normalizeAddress(a.Address)
				if seen[addr] {
					continue
				}
				seen[addr] = true
				out = append(out, addr)
			}
		}
	}
	return out, nil
}

// normalizeAddress lower-cases the domain of a bare address.
func normalizeAddress(addr string) string {
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return addr
	}
	return addr[:at+1] + strings.ToLower(addr[at+1:])
}

// Subject returns a stored message's decoded subject, for the notice that
// says it wasn't sent.
func Subject(raw []byte) (string, error) {
	h, err := readHeader(raw)
	if err != nil {
		return "", err
	}
	s, err := h.Subject()
	if err != nil {
		return "", fmt.Errorf("schedule: decode subject: %w", err)
	}
	return s, nil
}

// PrepareForSending returns the bytes to hand to SMTP for a stored message:
// Date becomes now, because the message was composed earlier and should read
// as sent when it goes out, and every Bcc field is dropped with its folded
// lines, so blind recipients stay blind. Everything else, the other fields
// with their order and folding, the line endings and the whole body, is kept
// byte for byte: rebuilding the message could change a signed part or its
// encoding. A message without a Date gets one at the end of its header.
func PrepareForSending(raw []byte, now time.Time) ([]byte, error) {
	return rewriteHeader(raw, now, true)
}

// PrepareSentCopy is PrepareForSending for the copy kept in Sent: the same
// new Date, so the copy matches what went out, but Bcc is kept, as a normal
// send keeps it in the sender's own copy.
func PrepareSentCopy(raw []byte, now time.Time) ([]byte, error) {
	return rewriteHeader(raw, now, false)
}

// EnvelopeFrom returns the address in a stored message's From field, the
// envelope sender it goes out from.
func EnvelopeFrom(raw []byte) (string, error) {
	h, err := readHeader(raw)
	if err != nil {
		return "", err
	}
	from, err := h.AddressList("From")
	if err != nil {
		return "", fmt.Errorf("schedule: parse From: %w", err)
	}
	if len(from) == 0 {
		return "", errors.New("schedule: the message has no From address")
	}
	return from[0].Address, nil
}

// rewriteHeader sets Date to now and, with dropBcc, drops every Bcc field,
// keeping everything else byte for byte.
func rewriteHeader(raw []byte, now time.Time, dropBcc bool) ([]byte, error) {
	headerEnd, separatorEOL := splitHeader(raw)
	header := raw[:headerEnd]

	eol := lineEnding(raw)
	if separatorEOL != "" {
		eol = separatorEOL
	}
	dateField := "Date: " + now.Format(dateLayout) + eol

	out := make([]byte, 0, len(raw)+len(dateField))
	dateWritten := false
	for len(header) > 0 {
		n := fieldLength(header)
		field := header[:n]
		header = header[n:]

		colon := bytes.IndexByte(field, ':')
		if colon <= 0 || isFoldSpace(field[0]) {
			return nil, errMalformedHeader
		}
		name := string(bytes.TrimRight(field[:colon], " \t"))
		switch {
		case dropBcc && strings.EqualFold(name, "Bcc"):
			continue
		case strings.EqualFold(name, "Date"):
			// A second Date would contradict the new one; keep only ours.
			if dateWritten {
				continue
			}
			out = append(out, "Date: "+now.Format(dateLayout)...)
			out = append(out, fieldEOL(field, eol)...)
			dateWritten = true
		default:
			out = append(out, field...)
		}
	}
	if !dateWritten {
		if len(out) > 0 && out[len(out)-1] != '\n' {
			// The header ran to the end of the message without a newline.
			out = append(out, eol...)
		}
		out = append(out, dateField...)
	}
	return append(out, raw[headerEnd:]...), nil
}

// splitHeader returns where raw's header fields end, which is the start of
// the empty line before the body, or len(raw) when there's no body, and
// that empty line's line ending.
func splitHeader(raw []byte) (headerEnd int, separatorEOL string) {
	for i := 0; i < len(raw); {
		next := bytes.IndexByte(raw[i:], '\n')
		if next < 0 {
			return len(raw), ""
		}
		line := raw[i : i+next+1]
		switch string(line) {
		case "\r\n", "\n":
			return i, string(line)
		}
		i += next + 1
	}
	return len(raw), ""
}

// fieldLength returns the length of the first field in header: its line and
// every folded line after it, newlines included.
func fieldLength(header []byte) int {
	n := 0
	for {
		next := bytes.IndexByte(header[n:], '\n')
		if next < 0 {
			return len(header)
		}
		n += next + 1
		if n >= len(header) || !isFoldSpace(header[n]) {
			return n
		}
	}
}

// fieldEOL is the line ending a field used, so its replacement keeps it.
func fieldEOL(field []byte, fallback string) string {
	switch {
	case bytes.HasSuffix(field, []byte("\r\n")):
		return "\r\n"
	case bytes.HasSuffix(field, []byte("\n")):
		return "\n"
	default:
		return fallback
	}
}

// lineEnding is the line ending of raw's first line; CRLF, the wire format,
// when there is none.
func lineEnding(raw []byte) string {
	i := bytes.IndexByte(raw, '\n')
	if i > 0 && raw[i-1] == '\r' || i < 0 {
		return "\r\n"
	}
	return "\n"
}

func isFoldSpace(b byte) bool { return b == ' ' || b == '\t' }
