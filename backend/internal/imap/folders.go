package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ListFolders returns the full folder list for the connected account. Per
// contracts/engine.go.md, this issues a live LIST (and, for selectable
// folders, a follow-up STATUS) round trip to the server on every call; it
// never serves a cached result.
//
// It issues one LIST command to discover the folder hierarchy (names,
// delimiters, attributes), then one STATUS command per selectable folder to
// fetch MESSAGES/UNSEEN/UIDVALIDITY. Folders carrying the \Noselect
// attribute are still included in the returned slice (LIST does not require
// select-ability), but STATUS is not issued against them since \Noselect
// mailboxes are, by definition, not addressable that way; such folders are
// reported with zero-value Exists/Unseen/UIDValidity.
func (s *Session) ListFolders(ctx context.Context) ([]Folder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var listData []*imap.ListData
	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.List("", "*", nil).Collect()
		if err != nil {
			return err
		}
		listData = data
		return nil
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list folders: canceled", "accountID", s.AccountID, "error", err)
			return nil, fmt.Errorf("imap: list folders: %w", err)
		}
		s.logger().Error("imap: list folders: LIST failed", "accountID", s.AccountID, "error", err)
		return nil, fmt.Errorf("imap: list folders: %w", &ErrUnavailable{Err: err})
	}

	folders := make([]Folder, 0, len(listData))
	for _, ld := range listData {
		attrs := make([]string, 0, len(ld.Attrs))
		noSelect := false
		for _, a := range ld.Attrs {
			attrs = append(attrs, string(a))
			if a == imap.MailboxAttrNoSelect {
				noSelect = true
			}
		}

		delim := ""
		if ld.Delim != 0 {
			delim = string(ld.Delim)
		}

		f := Folder{
			Name:       ld.Mailbox,
			Delimiter:  delim,
			Attributes: attrs,
		}

		if !noSelect {
			var statusData *imap.StatusData
			if err := s.runCommand(ctx, func(c *imapclient.Client) error {
				data, err := c.Status(ld.Mailbox, &imap.StatusOptions{
					NumMessages: true,
					NumUnseen:   true,
					UIDValidity: true,
				}).Wait()
				if err != nil {
					return err
				}
				statusData = data
				return nil
			}); err != nil {
				if isCtxErr(err) {
					s.logger().Info("imap: list folders: status canceled", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
					return nil, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, err)
				}
				s.logger().Error("imap: list folders: STATUS failed", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
				return nil, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, &ErrUnavailable{Err: err})
			}

			f.UIDValidity = statusData.UIDValidity
			if statusData.NumMessages != nil {
				f.Exists = *statusData.NumMessages
			}
			if statusData.NumUnseen != nil {
				f.Unseen = *statusData.NumUnseen
			}
		}

		folders = append(folders, f)
	}

	s.logger().Debug("imap: listed folders", "accountID", s.AccountID, "count", len(folders))

	return folders, nil
}
