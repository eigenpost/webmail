package imap

import (
	"context"
	"fmt"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// appendMessage APPENDs raw (a complete RFC 5322 message) to folder with
// flags, and returns the new message's UID (specs/009-drafts-backend
// research.md §3):
//
//   - from the APPENDUID response code when the server supports UIDPLUS (or
//     IMAP4rev2), otherwise
//   - from a UID SEARCH HEADER Message-ID <messageID> in folder, which must
//     match exactly one message.
//
// Any other outcome returns ErrUIDUnknown rather than a guessed UID -- the
// caller's next replace/delete would otherwise target the wrong message.
// messageID may be empty when the caller doesn't need the UID (a Sent copy):
// the fallback search is then skipped and (0, nil) is returned when the
// server sent no APPENDUID.
//
// raw is a size-bounded []byte rather than an io.Reader because APPEND's
// literal needs its exact length up front.
func (s *Session) appendMessage(ctx context.Context, folder string, raw []byte, flags []imap.Flag, messageID string) (uint32, error) {
	_, uid, err := s.appendWithValidity(ctx, folder, raw, flags, messageID)
	return uid, err
}

// appendWithValidity is appendMessage that also returns folder's
// UIDVALIDITY, which a UID must be stored with to be trusted later: from
// APPENDUID, else from the SELECT the Message-ID search made. Both are 0
// when messageID is empty and the server sent no APPENDUID.
func (s *Session) appendWithValidity(ctx context.Context, folder string, raw []byte, flags []imap.Flag, messageID string) (uidValidity, uid uint32, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}

	var appendData *imap.AppendData
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: time.Now()})
		if _, err := cmd.Write(raw); err != nil {
			if cerr := cmd.Close(); cerr != nil {
				s.logger().Debug("imap: append: close after failed write", "accountID", s.AccountID, "error", cerr)
			}
			return err
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		data, err := cmd.Wait()
		if err != nil {
			return err
		}
		appendData = data
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: append: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return 0, 0, err
		}
		s.logger().Error("imap: append: APPEND failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return 0, 0, fmt.Errorf("imap: append to %q: %w", folder, err)
	}

	if appendData != nil && appendData.UID != 0 {
		return appendData.UIDValidity, uint32(appendData.UID), nil
	}
	if messageID == "" {
		return 0, 0, nil
	}

	uid, err = s.uidByMessageID(ctx, folder, messageID)
	if err != nil {
		return 0, 0, err
	}
	// uidByMessageID selected folder, so this answers from that SELECT.
	_, uidValidity, err = s.selectFolderValidity(ctx, folder)
	if err != nil {
		return 0, 0, &ErrUIDUnknown{Folder: folder, Err: err}
	}
	return uidValidity, uid, nil
}

// uidByMessageID finds the single message in folder whose Message-ID header
// is messageID (appendMessage's no-UIDPLUS fallback). Every message this
// package appends carries a freshly generated Message-ID, so more than one
// match means something else wrote the same ID -- reported as ErrUIDUnknown
// rather than picking one.
func (s *Session) uidByMessageID(ctx context.Context, folder, messageID string) (uint32, error) {
	if _, err := s.selectFolder(ctx, folder); err != nil {
		return 0, &ErrUIDUnknown{Folder: folder, Err: err}
	}

	criteria := &imap.SearchCriteria{
		Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: messageID}},
	}

	var searchData *imap.SearchData
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return err
		}
		searchData = data
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return 0, err
		}
		s.logger().Error("imap: append: Message-ID search failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return 0, &ErrUIDUnknown{Folder: folder, Err: err}
	}

	matched := searchData.AllUIDs()
	if len(matched) != 1 {
		s.logger().Warn("imap: append: Message-ID search did not find exactly one message", "accountID", s.AccountID, "folder", folder, "matches", len(matched))
		return 0, &ErrUIDUnknown{Folder: folder}
	}
	return uint32(matched[0]), nil
}
