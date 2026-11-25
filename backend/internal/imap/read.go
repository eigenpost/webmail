package imap

import (
	"context"

	"github.com/emersion/go-imap/v2/imapclient"
)

// runReadCommand is runCommand for commands that only read (SELECT, LIST,
// STATUS, SEARCH, SORT, FETCH). If the connection fails underneath one --
// a transport error, not a NO/BAD answer and not a cancellation -- it
// reconnects with the last Connect's config, re-selects the folder that was
// selected, and runs fn once more.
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

	s.logger().Info("imap: read failed on a dropped connection; reconnecting once", "accountID", s.AccountID, "error", err)
	connectErr, selectErr := s.reconnect(ctx, selected)
	if connectErr != nil {
		return err
	}
	if selectErr != nil {
		return selectErr
	}
	return s.runCommand(ctx, fn)
}

// reconnect connects again with the last Connect's config and selects
// folder ("" selects nothing). It returns Connect's failure, logged, or
// else the SELECT's as selectFolder returns it.
func (s *Session) reconnect(ctx context.Context, folder string) (connectErr, selectErr error) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	if err := s.Connect(ctx, cfg); err != nil {
		s.logger().Warn("imap: reconnect failed", "accountID", s.AccountID, "error", err)
		return err, nil
	}
	if folder != "" {
		if _, err := s.selectFolder(ctx, folder); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// shouldRetryRead reports whether err is a connection failure a read may be
// retried after: not a server answer, not the caller giving up, and a
// config to reconnect with is known. An answer go-imap could not decode is
// not retried: the server would send the same bytes again.
func (s *Session) shouldRetryRead(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || isCtxErr(err) || IsMalformedResponse(err) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken && s.cfg.Host != ""
}
