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
// The DestUID carries the destination UID and destFolder's UIDVALIDITY from
// the server's COPYUID response code (RFC 4315 UIDPLUS), present when the
// server supports it -- Known is false when it doesn't, since there is then
// no reliable way to learn the copied message's new identity in destFolder
// (same "caller must not guess, must re-list destFolder" contract as Move).
// A non-zero uidValidity is checked against folder's first
// (selectForAction).
func (s *Session) Copy(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (DestUID, error) {
	if err := ctx.Err(); err != nil {
		return DestUID{}, err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: copy: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return DestUID{}, fmt.Errorf("imap: copy: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return DestUID{}, fmt.Errorf("imap: copy: uid %d in %q: %w", uid, folder, staleErr)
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
			return DestUID{}, copyErr
		}
		s.logger().Error("imap: copy: failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "error", copyErr)
		// A destFolder the server reports missing is ErrNotFound (404);
		// any other failure is returned as is.
		return DestUID{}, fmt.Errorf("imap: copy: uid %d from %q to %q: %w", uid, folder, destFolder, missingMailboxFailure(destFolder, copyErr))
	}

	dest := destUIDFromCopyData(data)
	s.logger().Debug("imap: copied message", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "newUID", dest.UID, "newUIDKnown", dest.Known)
	return dest, nil
}

// destUIDFromCopyData extracts the single destination UID and the
// destination's UIDVALIDITY from a *imap.CopyData (populated only when the
// server returned a COPYUID response code, i.e. only when it supports
// UIDPLUS). Known is false whenever that data isn't present/usable, rather
// than guessing (mirrors destUIDFromMoveData in actions.go).
func destUIDFromCopyData(data *imap.CopyData) DestUID {
	if data == nil {
		return DestUID{}
	}
	nums, dynamicOK := data.DestUIDs.Nums()
	if !dynamicOK || len(nums) != 1 {
		return DestUID{}
	}
	return DestUID{UID: uint32(nums[0]), UIDValidity: data.UIDValidity, Known: true}
}
