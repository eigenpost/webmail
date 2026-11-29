package compose

import (
	"fmt"
	"strings"
)

// The threading headers of a reply or forward.

const (
	// MaxReferencesInput caps how many references a caller may give
	// before trimming, so a huge list is refused instead of checked id by
	// id. A real thread's list is trimmed to 11 by the app already.
	MaxReferencesInput = 100
	// ReferencesKeepLast is how many of the newest references survive the
	// trim, after the first one (the thread root).
	ReferencesKeepLast = 10
	// MaxMessageIDLen keeps one id (plus "In-Reply-To: " or the folding
	// space) under RFC 5322's 998-octet line limit, so the header writer
	// never has to break an id in the middle.
	MaxMessageIDLen = 900
)

// ThreadingProblem checks an In-Reply-To (nil when absent) and a
// References list. It returns a message naming the offending field
// ("inReplyTo: ...", "references: ...", "references[i]: ..."), or "" when
// both are valid or absent. It does not trim; see TrimReferences.
func ThreadingProblem(inReplyTo *string, references []string) string {
	if inReplyTo != nil {
		if reason := MessageIDProblem(*inReplyTo); reason != "" {
			return "inReplyTo: " + reason
		}
	}
	if len(references) > MaxReferencesInput {
		return fmt.Sprintf("references: more than %d entries", MaxReferencesInput)
	}
	for i, id := range references {
		if reason := MessageIDProblem(id); reason != "" {
			return fmt.Sprintf("references[%d]: %s", i, reason)
		}
	}
	return ""
}

// TrimReferences keeps the first id and the last ReferencesKeepLast when
// refs holds more than ReferencesKeepLast+1 ids (RFC 5322 §3.6.4 advice).
func TrimReferences(refs []string) []string {
	if len(refs) <= ReferencesKeepLast+1 {
		return refs
	}
	out := make([]string, 0, ReferencesKeepLast+1)
	out = append(out, refs[0])
	return append(out, refs[len(refs)-ReferencesKeepLast:]...)
}

// MessageIDProblem reports why id is not exactly one message-id
// "<local@domain>", or "" when it is: angle brackets around it, one "@"
// with a non-empty part on each side, and only printable ASCII other than
// "<" and ">" in between (so no whitespace, CR or LF).
func MessageIDProblem(id string) string {
	if len(id) > MaxMessageIDLen {
		return fmt.Sprintf("message-id longer than %d characters", MaxMessageIDLen)
	}
	if len(id) < 2 || id[0] != '<' || id[len(id)-1] != '>' {
		return "must be one message-id in angle brackets, <local@domain>"
	}
	inner := id[1 : len(id)-1]
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c < '!' || c > '~' || c == '<' || c == '>' {
			return "message-id may contain only printable ASCII without spaces or angle brackets"
		}
	}
	local, domain, found := strings.Cut(inner, "@")
	if !found || strings.Contains(domain, "@") {
		return "message-id must contain exactly one @"
	}
	if local == "" || domain == "" {
		return "message-id must have a part before and after the @"
	}
	return ""
}
