package imap

import (
	"context"

	"github.com/emersion/go-imap/v2/imapclient"
)

// runReadCommand is runCommand for commands that only read (SELECT, LIST,
// STATUS, SEARCH, SORT, FETCH). If the connection fails underneath one --
// a transport error, not a NO/BAD answer and not a cancellation -- it
// reconnects with the last Connect's config, re-selects the folder that was
// selected, and runs fn once more (specs/010 research.md §4, FR-005).
//
// Commands that change mail (APPEND, STORE, COPY, MOVE, EXPUNGE, CREATE,
// RENAME, DELETE, SUBSCRIBE) must keep using runCommand: the server may
// already have applied one whose answer was lost, so it is never repeated
// automatically.
func (s *Session) runReadCommand(ctx context.Context, fn func(*imapclient.Client) error) error {
	s.mu.Lock()
	selected := s.selectedFolder
	s.mu.Unlock()

	err := s.runCommand(ctx, fn)
	if !s.shouldRetryRead(ctx, err) {
		return err
	}

	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	s.logger().Info("imap: read failed on a dropped connection; reconnecting once", "accountID", s.AccountID, "error", err)
	if cerr := s.Connect(ctx, cfg); cerr != nil {
		s.logger().Warn("imap: reconnect for read retry failed", "accountID", s.AccountID, "error", cerr)
		return err
	}
	if selected != "" {
		if _, serr := s.selectFolder(ctx, selected); serr != nil {
			return serr
		}
	}
	return s.runCommand(ctx, fn)
}

// shouldRetryRead reports whether err is a connection failure a read may be
// retried after: not a server answer, not the caller giving up, and a
// config to reconnect with is known.
func (s *Session) shouldRetryRead(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || isCtxErr(err) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken && s.cfg.Host != ""
}
