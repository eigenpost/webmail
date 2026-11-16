package imap

import (
	"context"
	"fmt"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// FolderCounts is one STATUS of a folder: enough to tell that mail arrived
// (UIDNext rose under the same UIDValidity) and how much of it is unread.
type FolderCounts struct {
	Messages    uint32
	Unseen      uint32
	UIDNext     uint32
	UIDValidity uint32
}

// FolderCounts reads folder's message and unseen counts, UIDNEXT and
// UIDVALIDITY with one STATUS, without selecting it.
func (s *Session) FolderCounts(ctx context.Context, folder string) (FolderCounts, error) {
	var data *imap.StatusData
	if err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.Status(folder, &imap.StatusOptions{NumMessages: true, NumUnseen: true, UIDNext: true, UIDValidity: true}).Wait()
		return err
	}); err != nil {
		return FolderCounts{}, fmt.Errorf("imap: status %q: %w", folder, err)
	}
	out := FolderCounts{UIDNext: uint32(data.UIDNext), UIDValidity: data.UIDValidity}
	if data.NumMessages != nil {
		out.Messages = *data.NumMessages
	}
	if data.NumUnseen != nil {
		out.Unseen = *data.NumUnseen
	}
	return out, nil
}

// Arrival is one new message as a notification names it.
type Arrival struct {
	UID     uint32
	Seen    bool
	From    []Address
	Subject string
}

// Arrivals is what NewArrivals found: how many messages counted, the
// newest of them, oldest first, and the highest UID read, counted or not.
type Arrivals struct {
	Count   int
	Latest  []Arrival
	Highest uint32
}

// NewArrivals reads ENVELOPE and FLAGS of every message in folder from UID
// fromUID up, under uidValidity (ErrUIDValidityChanged otherwise). counts
// decides which messages count; at most keep of the newest counted are
// returned. Messages are read one at a time and not kept, so a large import
// costs time but not memory.
func (s *Session) NewArrivals(ctx context.Context, folder string, uidValidity, fromUID uint32, counts func(Arrival) bool, keep int) (Arrivals, error) {
	if err := ctx.Err(); err != nil {
		return Arrivals{}, err
	}
	if fromUID == 0 {
		fromUID = 1
	}
	// A fresh SELECT, so mail that arrived since this session last had the
	// folder open is seen.
	if err := s.selectChecked(ctx, folder, uidValidity, "new arrivals"); err != nil {
		return Arrivals{}, err
	}
	var set imap.UIDSet
	set.AddRange(imap.UID(fromUID), 0)
	var out Arrivals
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		// A retry after a dropped connection starts over.
		out = Arrivals{}
		cmd := c.Fetch(set, &imap.FetchOptions{UID: true, Flags: true, Envelope: true})
		for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
			b, err := msg.Collect()
			if err != nil {
				return closeFetch(cmd, err)
			}
			// "n:*" also answers with the folder's last message when none
			// is at n or above.
			if uint32(b.UID) < fromUID {
				continue
			}
			out.Highest = max(out.Highest, uint32(b.UID))
			a := Arrival{UID: uint32(b.UID), Seen: slices.Contains(b.Flags, imap.FlagSeen)}
			if env := b.Envelope; env != nil {
				a.Subject = decodeWords(env.Subject)
				a.From = mapAddresses(env.From)
				for i := range a.From {
					a.From[i].Name = decodeWords(a.From[i].Name)
				}
			}
			if !counts(a) {
				continue
			}
			out.Count++
			if keep > 0 {
				if len(out.Latest) == keep {
					out.Latest = slices.Delete(out.Latest, 0, 1)
				}
				out.Latest = append(out.Latest, a)
			}
		}
		return cmd.Close()
	})
	if err != nil {
		return Arrivals{}, s.readFailure("new arrivals: fetch", folder, err)
	}
	return out, nil
}

// closeFetch ends cmd after err stopped reading it, keeping err.
func closeFetch(cmd *imapclient.FetchCommand, err error) error {
	if cerr := cmd.Close(); cerr != nil {
		return fmt.Errorf("%w (and closing the fetch: %v)", err, cerr)
	}
	return err
}
