package schedule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Origin kinds, as the compose request names them.
const (
	OriginReply   = "reply"
	OriginForward = "forward"
)

var (
	// ErrKeywordNotKept is an original whose folder lists its permanent
	// flags without the keyword or `\*`, so the mark would not stick.
	ErrKeywordNotKept = errors.New("schedule: the folder does not keep the keyword")
	// ErrOriginGone is an original that, read back after marking, is gone or
	// lacks the flag: a UID STORE on a missing UID succeeds (RFC 9051
	// §6.4.6), so only the read-back tells.
	ErrOriginGone = errors.New("schedule: the original is gone or did not keep the flag")
)

// OriginMarker is what marking an original needs from a mail session;
// imap.Engine has it.
type OriginMarker interface {
	PermanentFlags(ctx context.Context, folder string) ([]string, error)
	SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error
	FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error)
}

// OriginFlag is the flag a sent reply or forward sets on its original:
// `\Answered`, or the IANA keyword `$Forwarded`. False for an unknown kind.
func OriginFlag(kind string) (string, bool) {
	switch kind {
	case OriginReply:
		return `\Answered`, true
	case OriginForward:
		return "$Forwarded", true
	}
	return "", false
}

// MarkOrigin sets the flag for o.Kind on the original, checked against
// o.UIDValidity, then reads it back. A keyword is skipped only when the
// folder's permanent flags are listed and keep neither it nor `\*`; with no
// list it is tried and the read-back decides. A send has already happened
// when this runs, so the caller only reports the error.
func MarkOrigin(ctx context.Context, m OriginMarker, o Origin) error {
	flag, ok := OriginFlag(o.Kind)
	if !ok {
		return fmt.Errorf("schedule: unknown origin kind %q", o.Kind)
	}
	if !strings.HasPrefix(flag, `\`) {
		permanent, err := m.PermanentFlags(ctx, o.Folder)
		if err != nil {
			return fmt.Errorf("schedule: permanent flags: %w", err)
		}
		if !imap.FlagPermitted(permanent, flag) {
			return ErrKeywordNotKept
		}
	}
	if err := m.SetFlags(ctx, o.Folder, o.UID, o.UIDValidity, []string{flag}, nil); err != nil {
		return fmt.Errorf("schedule: set %s: %w", flag, err)
	}
	rows, uidValidity, err := m.FetchMessagesByUID(ctx, o.Folder, []uint32{o.UID}, true)
	if err != nil {
		return fmt.Errorf("schedule: read back %s: %w", flag, err)
	}
	if uidValidity != o.UIDValidity || len(rows) != 1 || !slices.ContainsFunc(rows[0].Flags, func(f string) bool { return strings.EqualFold(f, flag) }) {
		return ErrOriginGone
	}
	return nil
}
