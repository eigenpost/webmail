package api

import (
	"fmt"
	"strings"
)

// Threading headers on send and drafts (specs/018 contracts/reply-forward.md).

const (
	// maxReferencesInput caps how many references a request may carry
	// before trimming, so a huge array is refused instead of validated id
	// by id. A real thread's list is trimmed to 11 by the client already.
	maxReferencesInput = 100
	// referencesKeepLast is how many of the newest references survive the
	// trim, after the first one (the thread root).
	referencesKeepLast = 10
	// maxMessageIDLen keeps one id (plus "In-Reply-To: " or the folding
	// space) under RFC 5322's 998-octet line limit, so the header writer
	// never has to break an id in the middle.
	maxMessageIDLen = 900
)

// validateThreading checks req's inReplyTo and references and trims
// references to the first id plus the last 10 when more than 11 are given.
// It returns a message naming the offending field, or "" when the fields
// are valid (or absent).
func validateThreading(req *composeRequestBody) string {
	if req.InReplyTo != nil {
		if reason := messageIDProblem(*req.InReplyTo); reason != "" {
			return "inReplyTo: " + reason
		}
	}
	if len(req.References) > maxReferencesInput {
		return fmt.Sprintf("references: more than %d entries", maxReferencesInput)
	}
	for i, id := range req.References {
		if reason := messageIDProblem(id); reason != "" {
			return fmt.Sprintf("references[%d]: %s", i, reason)
		}
	}
	req.References = trimReferences(req.References)
	return ""
}

// trimReferences keeps the first id and the last referencesKeepLast when
// refs holds more than referencesKeepLast+1 ids (RFC 5322 §3.6.4 advice).
func trimReferences(refs []string) []string {
	if len(refs) <= referencesKeepLast+1 {
		return refs
	}
	out := make([]string, 0, referencesKeepLast+1)
	out = append(out, refs[0])
	return append(out, refs[len(refs)-referencesKeepLast:]...)
}

// messageIDProblem reports why id is not exactly one message-id
// "<local@domain>", or "" when it is: angle brackets around it, one "@"
// with a non-empty part on each side, and only printable ASCII other than
// "<" and ">" in between (so no whitespace, CR or LF).
func messageIDProblem(id string) string {
	if len(id) > maxMessageIDLen {
		return fmt.Sprintf("message-id longer than %d characters", maxMessageIDLen)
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
