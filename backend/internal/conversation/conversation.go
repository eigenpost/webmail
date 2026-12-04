// Package conversation links messages into conversations by their reply
// headers and builds the conversation list's rows. It is pure: entries come in, rows go
// out, nothing touches the network.
//
// Two messages are in one conversation when one names the other's
// Message-ID in In-Reply-To or References, or both name a common id.
// Subjects never link.
package conversation

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxParticipants is the most participants a row lists.
const MaxParticipants = 4

// MutedKeyword marks every message of a conversation the person muted.
const MutedKeyword = "$Muted"

// Participant is one From address of a conversation.
type Participant struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Entry is one message as the index knows it. Ids are without angle
// brackets; Date is the envelope Date, or INTERNALDATE when it has none.
type Entry struct {
	Folder         string
	UID            uint32
	UIDValidity    uint32
	Date           time.Time
	MessageID      string
	InReplyTo      []string
	References     []string
	From           []Participant
	Flags          []string
	HasAttachments bool
}

// Row is one conversation of the folder read.
type Row struct {
	// Latest is the newest member in the folder read.
	Latest       Entry
	Count        int
	Participants []Participant
	// Unread: a member in the folder read lacks \Seen.
	Unread bool
	// Flagged and HasAttachments: any member, Sent included.
	Flagged        bool
	HasAttachments bool
	// Muted: any member, Sent included, carries MutedKeyword.
	Muted bool
	// Members, oldest first, every folder.
	Members []Entry
}

// NormalizeID returns id without surrounding space and angle brackets.
func NormalizeID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	return strings.TrimSpace(id)
}

// ids returns every id e names: its own Message-ID, In-Reply-To and
// References, normalized, empties left out.
func (e Entry) ids() []string {
	out := make([]string, 0, 2+len(e.InReplyTo)+len(e.References))
	for _, list := range [][]string{{e.MessageID}, e.InReplyTo, e.References} {
		for _, id := range list {
			if n := NormalizeID(id); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

// Group splits entries into conversations: the union of entries sharing
// any id. An entry naming no id is a conversation of its own. Each group
// is oldest first (Older); groups come in no particular order.
func Group(entries []Entry) [][]Entry {
	parent := make([]int, len(entries))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}

	byID := map[string]int{}
	for i, e := range entries {
		for _, id := range e.ids() {
			if j, ok := byID[id]; ok {
				union(j, i)
			} else {
				byID[id] = i
			}
		}
	}

	groups := map[int][]Entry{}
	order := []int{}
	for i, e := range entries {
		root := find(i)
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], e)
	}
	out := make([][]Entry, 0, len(order))
	for _, root := range order {
		g := groups[root]
		slices.SortFunc(g, Older)
		out = append(out, g)
	}
	return out
}

// Older orders entries oldest first: by date, then folder, then UID.
func Older(a, b Entry) int {
	return cmp.Or(a.Date.Compare(b.Date), strings.Compare(a.Folder, b.Folder), cmp.Compare(a.UID, b.UID))
}

// NewRow builds the row of one conversation (members oldest first) for
// folder. ok is false when no member is in folder: such a conversation has
// no row. own holds the reader's own addresses, lower-cased.
func NewRow(members []Entry, folder string, own map[string]bool) (Row, bool) {
	row := Row{Count: len(members), Members: members}
	found := false
	var mine []Participant
	seen := map[string]bool{}
	for _, m := range members {
		if m.Folder == folder {
			if !found || Older(row.Latest, m) < 0 {
				row.Latest = m
			}
			found = true
			if !hasFlag(m.Flags, `\Seen`) {
				row.Unread = true
			}
		}
		if hasFlag(m.Flags, `\Flagged`) {
			row.Flagged = true
		}
		if hasFlag(m.Flags, MutedKeyword) {
			row.Muted = true
		}
		if m.HasAttachments {
			row.HasAttachments = true
		}
		for _, p := range m.From {
			addr := strings.ToLower(strings.TrimSpace(p.Address))
			if addr == "" || seen[addr] {
				continue
			}
			seen[addr] = true
			p = Participant{Name: strings.TrimSpace(p.Name), Address: addr}
			if own[addr] {
				mine = append(mine, p)
			} else {
				row.Participants = append(row.Participants, p)
			}
		}
	}
	if !found {
		return Row{}, false
	}
	// Others first, the person's own address last; when there are more than fit, the
	// own address keeps its place (a row says "Bob, Carol, me"), so it is cut from the
	// others, never dropped itself.
	others := MaxParticipants
	if len(mine) > 0 {
		others--
		mine = mine[:1]
	}
	if len(row.Participants) > others {
		row.Participants = row.Participants[:others]
	}
	row.Participants = append(row.Participants, mine...)
	if row.Participants == nil {
		row.Participants = []Participant{}
	}
	return row, true
}

// Rows returns the conversations of entries that have a member in folder,
// newest first by their latest member (Newer).
func Rows(entries []Entry, folder string, own map[string]bool) []Row {
	groups := Group(entries)
	rows := make([]Row, 0, len(groups))
	for _, g := range groups {
		if row, ok := NewRow(WithoutCopies(g, folder), folder, own); ok {
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b Row) int { return Newer(a.Latest, b.Latest) })
	return rows
}

// Newer orders rows' latest members newest first: by date, then UID.
func Newer(a, b Entry) int {
	return cmp.Or(b.Date.Compare(a.Date), cmp.Compare(b.UID, a.UID))
}

// Of returns the conversation containing folder/uid within entries, oldest
// first, or nil when entries hold no such message.
func Of(entries []Entry, folder string, uid uint32) []Entry {
	for _, g := range Group(entries) {
		for _, e := range g {
			if e.Folder == folder && e.UID == uid {
				return WithoutCopies(g, folder)
			}
		}
	}
	return nil
}

// WithoutCopies drops the members outside folder that are copies of a member
// in it: the same Message-ID. Mail to oneself is delivered to the folder and
// saved in Sent, and would otherwise show twice. Same-id messages within one
// folder are separate messages and stay.
func WithoutCopies(members []Entry, folder string) []Entry {
	inFolder := map[string]bool{}
	for _, e := range members {
		if id := NormalizeID(e.MessageID); e.Folder == folder && id != "" {
			inFolder[id] = true
		}
	}
	if len(inFolder) == 0 {
		return members
	}
	out := make([]Entry, 0, len(members))
	for _, e := range members {
		if e.Folder != folder && inFolder[NormalizeID(e.MessageID)] {
			continue
		}
		out = append(out, e)
	}
	return out
}

func hasFlag(flags []string, want string) bool {
	for _, f := range flags {
		if strings.EqualFold(f, want) {
			return true
		}
	}
	return false
}

// Cursor is the position after one page of rows: the last row's latest
// member's date and UID, and the folder's UIDVALIDITY when it was issued
// (0: unknown, never stale).
type Cursor struct {
	Date        time.Time
	UID         uint32
	UIDValidity uint32
}

// ErrBadCursor is a nextBefore value this package did not write.
var ErrBadCursor = errors.New("conversation: invalid cursor")

// CursorAfter is the cursor following row.
func CursorAfter(row Row, uidValidity uint32) Cursor {
	return Cursor{Date: row.Latest.Date, UID: row.Latest.UID, UIDValidity: uidValidity}
}

// String encodes c as "date|uid|uidValidity" (opaque to clients).
func (c Cursor) String() string {
	return c.Date.UTC().Format(time.RFC3339) + "|" + strconv.FormatUint(uint64(c.UID), 10) + "|" + strconv.FormatUint(uint64(c.UIDValidity), 10)
}

// ParseCursor decodes String's output. "date|uid" (no UIDVALIDITY) is
// accepted too, with UIDValidity 0.
func ParseCursor(s string) (Cursor, error) {
	parts := strings.Split(s, "|")
	if len(parts) != 2 && len(parts) != 3 {
		return Cursor{}, ErrBadCursor
	}
	date, err := time.Parse(time.RFC3339, parts[0])
	if err != nil {
		return Cursor{}, ErrBadCursor
	}
	uid, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return Cursor{}, ErrBadCursor
	}
	c := Cursor{Date: date, UID: uint32(uid)}
	if len(parts) == 3 {
		v, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil {
			return Cursor{}, ErrBadCursor
		}
		c.UIDValidity = uint32(v)
	}
	return c, nil
}

// After reports whether e comes after the cursor in Newer's order (it is
// older, or as old with a lower UID). Dates compare to the second, the
// cursor's precision.
func (c Cursor) After(e Entry) bool {
	d := e.Date.Truncate(time.Second)
	cd := c.Date.Truncate(time.Second)
	if !d.Equal(cd) {
		return d.Before(cd)
	}
	return e.UID < c.UID
}

// Page returns up to limit rows of rows (newest first) after before (nil:
// from the start), and whether more rows follow.
func Page(rows []Row, before *Cursor, limit int) (page []Row, more bool) {
	start := 0
	if before != nil {
		start = len(rows)
		for i, r := range rows {
			if before.After(r.Latest) {
				start = i
				break
			}
		}
	}
	rest := rows[start:]
	if len(rest) > limit {
		return rest[:limit], true
	}
	return rest, false
}
