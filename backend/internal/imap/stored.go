package imap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// MaxRawMessageBytes caps what FetchRaw reads into memory. A message Eigenpost
// stored itself is at most the 35 MiB a composed message may be; the margin
// covers headers a server adds on APPEND.
const MaxRawMessageBytes = 40 << 20

// ErrRawTooLarge is FetchRaw's answer for a message over MaxRawMessageBytes.
var ErrRawTooLarge = errors.New("imap: message exceeds the raw fetch limit")

// FetchRaw returns uid's whole message in folder as stored, never setting
// \Seen. A non-zero uidValidity is checked like SetFlags'
// (*ErrUIDValidityChanged); a UID with no message is *ErrNotFound. Unlike
// FetchBodyPart it holds the bytes in memory, for a caller that must rewrite
// and resend them; a message over MaxRawMessageBytes is ErrRawTooLarge.
func (s *Session) FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error) {
	rc, _, err := s.FetchBodyPart(ctx, folder, uid, uidValidity, "")
	if err != nil {
		return nil, fmt.Errorf("imap: fetch raw: %w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(rc, MaxRawMessageBytes+1))
	// Close runs even after a failed read: the reader holds the session
	// until it is closed.
	closeErr := rc.Close()
	if readErr != nil {
		return nil, fmt.Errorf("imap: fetch raw: uid %d in %q: %w", uid, folder, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("imap: fetch raw: uid %d in %q: %w", uid, folder, closeErr)
	}
	if len(raw) > MaxRawMessageBytes {
		return nil, fmt.Errorf("imap: fetch raw: uid %d in %q: %w", uid, folder, ErrRawTooLarge)
	}
	return raw, nil
}

// FindFolder returns the server's name for the top-level folder called name,
// matched case-insensitively, since other mail apps may have created it with
// another case. A folder that can't be selected doesn't count. No match is
// *ErrNotFound.
func (s *Session) FindFolder(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return "", fmt.Errorf("imap: find folder %q: %w", name, err)
	}
	for _, f := range folders {
		if strings.EqualFold(f.Name, name) && !hasAttr(f.Attributes, `\Noselect`) && !hasAttr(f.Attributes, `\NonExistent`) {
			return f.Name, nil
		}
	}
	return "", fmt.Errorf("imap: find folder: %w", &ErrNotFound{Folder: name})
}

// EnsureFolder is FindFolder, creating the top-level folder name when none
// matches. A CREATE that fails because another connection created it first
// is answered by looking again.
func (s *Session) EnsureFolder(ctx context.Context, name string) (string, error) {
	found, err := s.FindFolder(ctx, name)
	var notFound *ErrNotFound
	if err == nil || !errors.As(err, &notFound) {
		return found, err
	}

	createErr := s.CreateFolder(ctx, "", name)
	if createErr == nil {
		s.logger().Info("imap: created missing folder", "accountID", s.AccountID, "folder", name)
		return name, nil
	}
	if isCtxErr(createErr) {
		return "", createErr
	}
	if found, err := s.FindFolder(ctx, name); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("imap: ensure folder: %w", createErr)
}

// AppendTo stores raw in folder with flags and returns folder's UIDVALIDITY
// and the new UID, from APPENDUID or, on a server without UIDPLUS, a search
// for raw's Message-ID as drafts are found. When neither gives exactly one
// UID the message is stored but *ErrUIDUnknown is returned: a guessed UID
// could later send or delete another message.
func (s *Session) AppendTo(ctx context.Context, folder string, flags []string, raw []byte) (uidValidity, uid uint32, err error) {
	imapFlags := make([]imap.Flag, len(flags))
	for i, f := range flags {
		imapFlags[i] = imap.Flag(f)
	}
	uidValidity, uid, err = s.appendWithValidity(ctx, folder, raw, imapFlags, rawMessageID(raw))
	if err != nil {
		return 0, 0, err
	}
	if uid == 0 {
		return 0, 0, fmt.Errorf("imap: append to %q: %w", folder, &ErrUIDUnknown{Folder: folder})
	}
	s.logger().Debug("imap: appended message", "accountID", s.AccountID, "folder", folder, "uid", uid)
	return uidValidity, uid, nil
}

// rawMessageID is raw's Message-ID without its angle brackets, or "" when
// the header block can't be read or has none.
func rawMessageID(raw []byte) string {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(msg.Header.Get("Message-Id")), "<>")
}

// DeleteUID permanently removes uid from folder, never through Trash. A
// non-zero uidValidity is checked like SetFlags'; a missing UID is
// *ErrNotFound. Without UIDPLUS the message is left \Deleted and
// *ErrUnsupported is returned rather than expunging the whole folder.
func (s *Session) DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error {
	flags, _, err := s.selectExisting(ctx, "delete", folder, uid, uidValidity)
	if err != nil {
		return err
	}
	if err := s.removeMessage(ctx, folder, uid, flags); err != nil {
		return fmt.Errorf("imap: delete: uid %d in %q: %w", uid, folder, err)
	}
	s.logger().Debug("imap: deleted message", "accountID", s.AccountID, "folder", folder, "uid", uid)
	return nil
}

// MoveToDrafts moves uid from folder to the Drafts folder (created if
// missing) and returns its UID there. It gains \Draft first, so the drafts
// code treats it as a draft it may replace. The new UID comes from COPYUID,
// else from a search of Drafts for its Message-ID; when neither finds it,
// the message is in Drafts and *ErrUIDUnknown is returned. A non-zero
// uidValidity is checked like SetFlags'; a missing UID is *ErrNotFound.
func (s *Session) MoveToDrafts(ctx context.Context, folder string, uid, uidValidity uint32) (uint32, error) {
	drafts, err := s.EnsureSpecialFolder(ctx, SpecialFolderDrafts)
	if err != nil {
		return 0, fmt.Errorf("imap: move to drafts: %w", err)
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	flags, messageID, err := s.selectExisting(ctx, "move to drafts", folder, uid, uidValidity)
	if err != nil {
		return 0, err
	}
	if !hasFlag(flags, imap.FlagDraft) {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, []string{string(imap.FlagDraft)}); err != nil {
			return 0, fmt.Errorf("imap: move to drafts: uid %d in %q: mark draft: %w", uid, folder, err)
		}
	}

	data, err := s.moveUIDs(ctx, folder, uidSet, drafts)
	if err != nil {
		if isCtxErr(err) {
			return 0, err
		}
		s.logger().Error("imap: move to drafts: failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "destFolder", drafts, "error", err)
		return 0, fmt.Errorf("imap: move to drafts: uid %d from %q: %w", uid, folder, missingMailboxFailure(drafts, err))
	}

	if dest := destUIDFromMoveData(data); dest.Known {
		s.logger().Debug("imap: moved message to drafts", "accountID", s.AccountID, "folder", folder, "uid", uid, "newUID", dest.UID)
		return dest.UID, nil
	}
	if messageID == "" {
		return 0, fmt.Errorf("imap: move to drafts: %w", &ErrUIDUnknown{Folder: drafts})
	}
	newUID, err := s.uidByMessageID(ctx, drafts, messageID)
	if err != nil {
		return 0, fmt.Errorf("imap: move to drafts: %w", err)
	}
	return newUID, nil
}

// selectExisting selects folder checked against uidValidity and returns
// uid's flags and its Message-ID without angle brackets ("" when it has
// none), so a caller can find the message again where the server reports no
// new UID. A UID with no message is *ErrNotFound. op is for error context.
func (s *Session) selectExisting(ctx context.Context, op, folder string, uid, uidValidity uint32) ([]imap.Flag, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	switch {
	case selectErr != nil:
		return nil, "", fmt.Errorf("imap: %s: select %q: %w", op, folder, selectErr)
	case staleErr != nil:
		return nil, "", fmt.Errorf("imap: %s: uid %d in %q: %w", op, uid, folder, staleErr)
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))
	var bufs []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		b, err := c.Fetch(uidSet, &imap.FetchOptions{UID: true, Flags: true, Envelope: true}).Collect()
		if err != nil {
			return err
		}
		bufs = b
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return nil, "", err
		}
		s.logger().Error("imap: "+op+": FETCH failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "error", err)
		return nil, "", fmt.Errorf("imap: %s: %w", op, &ErrUnavailable{Err: err})
	}
	for _, b := range bufs {
		if uint32(b.UID) != uid {
			continue
		}
		var messageID string
		if b.Envelope != nil {
			messageID = strings.Trim(b.Envelope.MessageID, "<>")
		}
		return b.Flags, messageID, nil
	}
	return nil, "", fmt.Errorf("imap: %s: %w", op, &ErrNotFound{Folder: folder, UID: uid})
}

// hasAttr reports whether attrs holds want, case-insensitively.
func hasAttr(attrs []string, want string) bool {
	for _, a := range attrs {
		if strings.EqualFold(a, want) {
			return true
		}
	}
	return false
}
