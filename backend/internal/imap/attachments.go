package imap

import (
	"github.com/emersion/go-imap/v2"
)

// hasAttachment reports whether bs (a message's BODYSTRUCTURE, as fetched
// alongside Envelope/Flags/Snippet in ListMessages/Search) has a part whose
// role is attachment. It uses the same roles as the structure route
// (structure.go's partRole), so the list's paperclip and the reading pane's
// attachment list never disagree: a message whose only extra part is an
// embedded cid: image has no paperclip (specs/017). bs is nil when
// BODYSTRUCTURE wasn't requested or the server returned none: treated as
// "no attachments" (never claim one exists when we don't know).
func hasAttachment(bs imap.BodyStructure) bool {
	parts, _, _ := classifyParts(bs)
	for _, p := range parts {
		if p.role == PartRoleAttachment {
			return true
		}
	}
	return false
}
