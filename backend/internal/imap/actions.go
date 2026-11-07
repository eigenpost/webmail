package imap

import (
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// trashCandidates/archiveCandidates are the case-insensitive built-in name
// fallback lists ResolveSpecialFolder consults when no folder advertises the
// corresponding SPECIAL-USE attribute (contracts/engine.go.md). Greenmail,
// this project's own dev/test IMAP server
// (backend/scripts/seed-dev-folders.py), creates plain "Trash"/"Archive" via
// raw IMAP CREATE with no SPECIAL-USE attribute, so this fallback path is the
// one actually exercised there.
//
// draftsCandidates/sentCandidates (specs/009-drafts-backend research.md §10)
// follow the same rule. Gmail's "[Gmail]/Drafts"/"[Gmail]/Sent Mail" resolve
// via their SPECIAL-USE attributes, not these names.
var (
	trashCandidates   = []string{"Trash", "Deleted Items"}
	archiveCandidates = []string{"Archive", "All Mail"}
	draftsCandidates  = []string{"Drafts"}
	sentCandidates    = []string{"Sent", "Sent Items", "Sent Mail"}
	junkCandidates    = []string{"Junk", "Spam"}
)

// SetFlags adds/removes IMAP flags on one message (e.g. `add: ["\Seen"]` to
// mark read, `remove: ["\Seen"]` to mark unread). Implements
// Engine.SetFlags (contracts/engine.go.md). Per the contract this is a live
// STORE round trip; no optimistic/cached flag state is kept by this package.
func (s *Session) SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: set flags: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return fmt.Errorf("imap: set flags: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: set flags: uid %d in %q: %w", uid, folder, staleErr)
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	if len(add) > 0 {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, add); err != nil {
			return fmt.Errorf("imap: set flags: add %v on uid %d in %q: %w", add, uid, folder, err)
		}
	}
	if len(remove) > 0 {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsDel, remove); err != nil {
			return fmt.Errorf("imap: set flags: remove %v on uid %d in %q: %w", remove, uid, folder, err)
		}
	}

	s.logger().Debug("imap: set flags", "accountID", s.AccountID, "folder", folder, "uid", uid, "add", add, "remove", remove)

	return nil
}

// PermanentFlags returns folder's PERMANENTFLAGS. Implements
// Engine.PermanentFlags. The selection is reset first so the flags come
// from this SELECT's response, not an earlier one.
func (s *Session) PermanentFlags(ctx context.Context, folder string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.ResetSelection()
	data, err := s.selectFolder(ctx, folder)
	if err != nil {
		return nil, fmt.Errorf("imap: permanent flags: select %q: %w", folder, err)
	}
	if data == nil {
		// Only possible if something selected folder between the reset
		// and the SELECT; the session is not shared, so this is a bug.
		return nil, fmt.Errorf("imap: permanent flags: select %q: no select data", folder)
	}

	flags := make([]string, 0, len(data.PermanentFlags))
	for _, f := range data.PermanentFlags {
		flags = append(flags, string(f))
	}
	return flags, nil
}

// FlagPermitted reports whether a STORE of flag may be kept permanently in
// a folder whose PERMANENTFLAGS are permanent: the list is empty (go-imap
// cannot tell a missing list, which RFC 3501 §7.1 says means every flag is
// permanent, from an empty one, so neither blocks the attempt), flag is
// listed, or it is a keyword (no leading `\`) and `\*` is listed. Flags
// compare case-insensitively (RFC 9051 §2.3.2).
func FlagPermitted(permanent []string, flag string) bool {
	if len(permanent) == 0 {
		return true
	}
	keyword := !strings.HasPrefix(flag, `\`)
	for _, p := range permanent {
		if strings.EqualFold(p, flag) || (keyword && p == string(imap.FlagWildcard)) {
			return true
		}
	}
	return false
}

// storeFlags issues one STORE (silent) command against numSet with the given
// op, fully draining the resulting FetchCommand (STORE re-uses the FETCH
// wire response shape in go-imap/v2) before returning.
func (s *Session) storeFlags(ctx context.Context, numSet imap.NumSet, op imap.StoreFlagsOp, flagNames []string) error {
	flags := make([]imap.Flag, 0, len(flagNames))
	for _, f := range flagNames {
		flags = append(flags, imap.Flag(f))
	}

	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		cmd := c.Store(numSet, &imap.StoreFlags{Op: op, Silent: true, Flags: flags}, nil)
		_, err := cmd.Collect()
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: store flags: canceled", "accountID", s.AccountID, "error", err)
			return err
		}
		s.logger().Error("imap: store flags: STORE failed", "accountID", s.AccountID, "error", err)
		// UID STORE on a UID that no longer exists succeeds (RFC 3501
		// §6.4.8), so a NO here is an unexpected server reply, not a
		// missing message: returned as is (500 internal_error at the API).
		return err
	}
	return nil
}

// ResolveSpecialFolder finds the real folder name for a well-known mailbox
// role. Implements Engine.ResolveSpecialFolder (contracts/engine.go.md).
// Per the contract this re-lists folders live on every call (one LIST,
// without ListFolders' counts) rather than caching a resolved name, so a
// folder created or renamed mid-session is picked up on the next call.
func (s *Session) ResolveSpecialFolder(ctx context.Context, kind SpecialFolder) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Names and attributes only: one LIST, no per-folder STATUS (specs/009:
	// draft autosave resolves Drafts on every save).
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return "", fmt.Errorf("imap: resolve special folder %q: %w", kind, err)
	}
	name, err := SpecialFolderIn(folders, kind)
	if err != nil {
		return "", fmt.Errorf("imap: resolve special folder %q: %w", kind, err)
	}
	return name, nil
}

// SpecialFolderIn picks the folder for kind out of an already-fetched
// folder list, by the same rules as ResolveSpecialFolder: a SPECIAL-USE
// attribute first, then a case-insensitive name from the built-in
// candidates. Returns ErrUnsupported when nothing matches. Callers that
// already hold a LIST (GET folders) use it to avoid another round trip
// (specs/011 B22).
func SpecialFolderIn(folders []Folder, kind SpecialFolder) (string, error) {
	var specialUseAttr string
	var candidates []string
	switch kind {
	case SpecialFolderTrash:
		specialUseAttr = string(imap.MailboxAttrTrash)
		candidates = trashCandidates
	case SpecialFolderArchive:
		specialUseAttr = string(imap.MailboxAttrArchive)
		candidates = archiveCandidates
	case SpecialFolderDrafts:
		specialUseAttr = string(imap.MailboxAttrDrafts)
		candidates = draftsCandidates
	case SpecialFolderSent:
		specialUseAttr = string(imap.MailboxAttrSent)
		candidates = sentCandidates
	case SpecialFolderJunk:
		specialUseAttr = string(imap.MailboxAttrJunk)
		candidates = junkCandidates
	default:
		return "", &ErrUnsupported{Capability: fmt.Sprintf("special-folder-kind:%s", kind)}
	}

	// (1) Server-declared SPECIAL-USE attribute takes priority.
	for _, f := range folders {
		for _, attr := range f.Attributes {
			if strings.EqualFold(attr, specialUseAttr) {
				return f.Name, nil
			}
		}
	}

	// (2) Case-insensitive name match against the built-in candidate list.
	for _, candidate := range candidates {
		for _, f := range folders {
			if strings.EqualFold(f.Name, candidate) {
				return f.Name, nil
			}
		}
	}

	return "", &ErrUnsupported{Capability: fmt.Sprintf("special-use:%s", specialUseAttr)}
}

// Move relocates one message from folder to destFolder. Implements
// Engine.Move (contracts/engine.go.md) via moveUIDs: UID MOVE when the
// server supports it, otherwise a checked UID COPY followed by removing
// exactly the copied UID (specs/011 research.md R1). A server with neither
// MOVE nor UIDPLUS gets ErrUnsupported before anything is copied.
//
// The DestUID carries the destination UID and destFolder's UIDVALIDITY from
// the server's COPYUID response code (RFC 4315 UIDPLUS), present on both the
// native MOVE and fallback COPY paths when the server supports it -- Known
// is false when it doesn't, since there is then no reliable way to learn
// the message's new identity in destFolder. A non-zero uidValidity is
// checked against folder's first (selectForAction).
func (s *Session) Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (DestUID, error) {
	if err := ctx.Err(); err != nil {
		return DestUID{}, err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: move: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return DestUID{}, fmt.Errorf("imap: move: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return DestUID{}, fmt.Errorf("imap: move: uid %d in %q: %w", uid, folder, staleErr)
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	data, moveErr := s.moveUIDs(ctx, folder, uidSet, destFolder)
	if moveErr != nil {
		if isCtxErr(moveErr) {
			s.logger().Info("imap: move: canceled", "accountID", s.AccountID, "error", moveErr)
			return DestUID{}, moveErr
		}
		s.logger().Error("imap: move: failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "error", moveErr)
		// A destFolder the server reports missing is ErrNotFound (404);
		// any other failure is returned as is.
		return DestUID{}, fmt.Errorf("imap: move: uid %d from %q to %q: %w", uid, folder, destFolder, missingMailboxFailure(destFolder, moveErr))
	}

	dest := destUIDFromMoveData(data)
	s.logger().Debug("imap: moved message", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", destFolder, "newUID", dest.UID, "newUIDKnown", dest.Known)
	return dest, nil
}

// moveUIDs moves uidSet from the currently selected folder (folder is used
// only for log context; the caller must already have SELECTed it) to
// destFolder, shared by Move and BulkMove (specs/011 research.md R1).
//
//   - MOVE (or IMAP4rev2): one UID MOVE.
//   - No MOVE but UIDPLUS: UID COPY, waiting for and checking its result;
//     only after it succeeds, UID STORE +FLAGS.SILENT (\Deleted) and
//     UID EXPUNGE of exactly uidSet (hardDeleteUIDPlusOnly). A failed COPY
//     leaves the source untouched.
//   - Neither: ErrUnsupported before anything is copied, since the only way
//     to remove the source would be a plain EXPUNGE, which also removes
//     every other \Deleted message in the folder.
//
// go-imap's own Client.Move is only ever called when the client itself sees
// MOVE: its fallback pipelines STORE and EXPUNGE without waiting for COPY,
// and uses plain EXPUNGE without UIDPLUS.
//
// The fallback's MoveData is built from the COPY's COPYUID data, so callers
// read destination UIDs the same way on both paths.
func (s *Session) moveUIDs(ctx context.Context, folder string, uidSet imap.UIDSet, destFolder string) (*imapclient.MoveData, error) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	rev2 := hasCapability(caps, imap4rev2Capability)

	if rev2 || hasCapability(caps, "MOVE") {
		var data *imapclient.MoveData
		err := s.runCommand(ctx, func(c *imapclient.Client) error {
			if !c.Caps().Has(imap.CapMove) {
				// Never let Client.Move take its unsafe COPY fallback.
				return &ErrUnsupported{Capability: "MOVE"}
			}
			var err error
			data, err = c.Move(uidSet, destFolder).Wait()
			return err
		})
		if err != nil {
			return nil, err
		}
		return data, nil
	}

	if !hasCapability(caps, "UIDPLUS") {
		s.logger().Warn("imap: move: server lacks MOVE and UIDPLUS; refusing before copy", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder)
		return nil, &ErrUnsupported{Capability: "MOVE"}
	}

	var copyData *imap.CopyData
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		var err error
		copyData, err = c.Copy(uidSet, destFolder).Wait()
		return err
	})
	if err != nil {
		// Nothing was flagged: the source is untouched.
		return nil, err
	}

	if err := s.hardDeleteUIDPlusOnly(ctx, folder, uidSet); err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: move: copied but source not removed", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "error", err)
		}
		return nil, fmt.Errorf("remove source after copy: %w", err)
	}

	data := &imapclient.MoveData{UIDValidity: copyData.UIDValidity}
	if len(copyData.SourceUIDs) > 0 && len(copyData.DestUIDs) > 0 {
		data.SourceUIDs = copyData.SourceUIDs
		data.DestUIDs = copyData.DestUIDs
	}
	return data, nil
}

// destUIDFromMoveData extracts the single destination UID and the
// destination's UIDVALIDITY from a *imapclient.MoveData (populated only when
// the server returned a COPYUID response code, i.e. only when it supports
// UIDPLUS). Known is false whenever that data isn't present/usable, rather
// than guessing.
func destUIDFromMoveData(data *imapclient.MoveData) DestUID {
	if data == nil || data.DestUIDs == nil {
		return DestUID{}
	}
	uidSet, isUIDSet := data.DestUIDs.(imap.UIDSet)
	if !isUIDSet {
		return DestUID{}
	}
	nums, dynamicOK := uidSet.Nums()
	if !dynamicOK || len(nums) != 1 {
		return DestUID{}
	}
	return DestUID{UID: uint32(nums[0]), UIDValidity: data.UIDValidity, Known: true}
}
