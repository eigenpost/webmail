package imap

import (
	"strings"

	"github.com/emersion/go-imap/v2"
)

// hasAttachment reports whether bs (a message's BODYSTRUCTURE, as fetched
// alongside Envelope/Flags/Snippet in ListMessages/Search) contains any part
// that qualifies as an attachment. bs is nil when BODYSTRUCTURE wasn't
// requested or the server returned none — treated as "no attachments",
// the safe default (never claim an attachment exists when we don't know).
//
// The rule mirrors the frontend's own client-side MIME parser exactly
// (frontend/src/lib/mime.ts's isAttachment): a part counts as an attachment
// if its Content-Disposition is "attachment", or it has a filename (from
// Content-Disposition or a Content-Type "name" parameter) and its main
// media type isn't "text" — the same test applied server-side to
// BODYSTRUCTURE's disposition/filename data instead of client-side to
// parsed MIME headers, so a message never disagrees with itself about
// whether it "has an attachment" depending on which view is looking.
func hasAttachment(bs imap.BodyStructure) bool {
	if bs == nil {
		return false
	}

	found := false
	bs.Walk(func(_ []int, part imap.BodyStructure) bool {
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			// A multipart container itself is never the attachment; keep
			// walking into its children.
			return true
		}

		disp := sp.Disposition()
		if disp != nil && strings.EqualFold(disp.Value, "attachment") {
			found = true
			return true
		}

		if sp.Filename() != "" && !strings.EqualFold(sp.Type, "text") {
			found = true
		}

		return true
	})
	return found
}
