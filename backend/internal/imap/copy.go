package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Copy copies one message from folder into destFolder, leaving the original
// in folder untouched. Implements Engine.Copy (contracts/engine.go.md,
// research.md §6): delegates directly to go-imap/v2's own Client.Copy, which
// implements the COPY command as specified by RFC 3501/RFC 4315 -- this
// package does not re-implement that on the wire.
//
// newUID/ok surface the destination UID from the server's COPYUID response
// code (RFC 4315 UIDPLUS), present when the server supports it -- ok is
// false (newUID meaningless) when it doesn't, since there is then no
// reliable way to learn the copied message's new identity in destFolder
// (same "caller must not guess, must re-list destFolder" contract as the
// existing Move method).
func (s *Session) Copy(ctx context.Context, folder string, uid uint32, destFolder string) (newUID uint32, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}

	if _, err := s.selectFolder(ctx, folder); err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: copy: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return 0, false, fmt.Errorf("imap: copy: select %q: %w", folder, err)
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	var data *imap.CopyData
	copyErr := s.runCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.Copy(uidSet, destFolder).Wait()
		return err
	})
	if copyErr != nil {
		if isCtxErr(copyErr) {
			s.logger().Info("imap: copy: canceled", "accountID", s.AccountID, "error", copyErr)
			return 0, false, copyErr
		}
		s.logger().Error("imap: copy: failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "error", copyErr)
		// Per contracts/engine.go.md's Move doc (same taxonomy note applies
		// here): e.g. a nonexistent destFolder returns a plain wrapped error
		// (no sentinel type), which writeImapError's default branch maps to
		// 404 not_found -- same as any other "no such mailbox" NO response
		// elsewhere in this package.
		return 0, false, fmt.Errorf("imap: copy: uid %d from %q to %q: %w", uid, folder, destFolder, copyErr)
	}

	newUID, ok = destUIDFromCopyData(data)
	s.logger().Debug("imap: copied message", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "newUID", newUID, "newUIDKnown", ok)
	return newUID, ok, nil
}

// destUIDFromCopyData extracts the single destination UID from a
// *imap.CopyData's DestUIDs (populated only when the server returned a
// COPYUID response code, i.e. only when it supports UIDPLUS). Returns
// ok == false whenever that data isn't present/usable, rather than guessing
// (mirrors destUIDFromMoveData in actions.go).
func destUIDFromCopyData(data *imap.CopyData) (newUID uint32, ok bool) {
	if data == nil {
		return 0, false
	}
	nums, dynamicOK := data.DestUIDs.Nums()
	if !dynamicOK || len(nums) != 1 {
		return 0, false
	}
	return uint32(nums[0]), true
}
