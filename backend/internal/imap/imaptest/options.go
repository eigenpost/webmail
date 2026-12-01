package imaptest

import (
	"strings"
	"time"
)

// Option configures a Server at construction time.
type Option func(*Server)

// WithGreenmailFromSearchQuirk reproduces Greenmail 2.1.0 (probed live):
// a SEARCH whose FROM value contains a space, ":", ",", ";" or "(" fails as
// a whole with BAD, even when FROM is only one branch of an OR.
func WithGreenmailFromSearchQuirk() Option {
	return func(s *Server) {
		s.fromSearchQuirk = true
	}
}

// WithGreenmailHeaderQuirk reproduces Greenmail 2.1.0 as the conversation
// index met it: every BODY[HEADER.FIELDS (...)] section comes
// back as an empty literal and ENVELOPE's In-Reply-To is always NIL, while
// BODY[HEADER] still carries the whole header.
func WithGreenmailHeaderQuirk() Option {
	return func(s *Server) {
		s.headerFieldsQuirk = true
	}
}

// WithCopyUIDSets makes UID COPY and UID MOVE of several messages answer
// COPYUID with UID sets, as real servers do. Without it only single-message
// commands carry COPYUID.
func WithCopyUIDSets() Option {
	return func(s *Server) { s.copyUIDSets = true }
}

// WithGreeting replaces the server's greeting line, e.g. to identify as
// GreenMail.
func WithGreeting(line string) Option {
	return func(s *Server) {
		s.greeting = line
	}
}

// WithID makes the server answer ID with fields, as a server names itself
// (RFC 2971). Without it ID is refused. Advertise ID with WithCapabilities
// for a client that asks only when it is offered.
func WithID(fields map[string]string) Option {
	return func(s *Server) {
		s.id = fields
	}
}

// WithRejectAuthzID makes AUTHENTICATE PLAIN fail when it carries an
// authorization identity, as a Dovecot without master users configured does.
func WithRejectAuthzID() Option {
	return func(s *Server) {
		s.rejectAuthzID = true
	}
}

// WithAppendFailure makes every APPEND respond NO, after consuming the
// literal, for the drafts' "APPEND fails" cases.
func WithAppendFailure() Option {
	return func(s *Server) {
		s.appendFails = true
	}
}

// WithCopyFailure makes every COPY/UID COPY respond NO without copying
// anything (MOVE is unaffected), for the move fallback's "COPY failed" case.
func WithCopyFailure() Option {
	return func(s *Server) {
		s.copyFails = true
	}
}

// WithRejectLogin makes every LOGIN/AUTHENTICATE attempt fail with a tagged
// NO response, simulating invalid/expired credentials (the
// ErrReauthRequired path).
func WithRejectLogin() Option {
	return func(s *Server) {
		s.rejectLogin = true
	}
}

// WithHangCommand configures the server to never respond to the named IMAP
// command (case-insensitive, e.g. "FETCH"). The connection simply stops
// producing output for that command until the server is Close()'d or the
// client gives up, simulating a stuck server for cancellation tests.
func WithHangCommand(cmd string) Option {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *Server) {
		s.hangCmds[cmd] = true
	}
}

// WithFailCommand makes the server answer every occurrence of cmd (a
// verb as the command log records it, e.g. "UID SORT") with a tagged NO,
// as a server that advertises an extension but fails it would.
func WithFailCommand(cmd string) Option {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *Server) {
		if s.failCmds == nil {
			s.failCmds = make(map[string]bool)
		}
		s.failCmds[cmd] = true
	}
}

// WithStallMidBody makes the server send only the first half of every
// BODY[] literal and then go silent until the server is Close()'d, as a
// stalled server would mid-download.
func WithStallMidBody() Option {
	return func(s *Server) {
		s.stallBody = true
	}
}

// WithBodyChunkDelay makes the server pause d between the 8-byte chunks of
// every BODY[] literal (default 1ms), as a slow but steadily progressing
// server would on a large download.
func WithBodyChunkDelay(d time.Duration) Option {
	return func(s *Server) {
		s.bodyChunkDelay = d
	}
}

// WithSectionPause makes the server send the first half of every
// BODY[<part>] and whole-message BODY[] literal, then wait until release
// is closed (or the server is Close()'d) before sending the rest, so a
// test can prove the client hands out a part's bytes before the server has
// finished sending it. Under it a BODY[] literal is paced like a section
// (64 KiB chunks past 4 KiB), not in 8-byte chunks.
func WithSectionPause(release <-chan struct{}) Option {
	return func(s *Server) {
		s.sectionPause = release
	}
}

// WithFolders configures the fake server's LIST/STATUS/SELECT/EXAMINE
// handlers to report the given folder topology instead of the default
// single hard-coded INBOX. Passing an empty/nil slice is equivalent to not
// supplying the option at all (default single-INBOX behavior).
func WithFolders(folders []Folder) Option {
	return func(s *Server) {
		s.folders = folders
	}
}

// WithLiveStatusUIDNext makes STATUS answer UIDNEXT with the folder's
// current next UID, the one SELECT reports, so a client polling STATUS sees
// mail added with AppendFromOutside. A folder's StatusUIDNext still wins
// when set.
func WithLiveStatusUIDNext() Option {
	return func(s *Server) { s.liveStatusUIDNext = true }
}

// WithCapabilities overrides the fake server's CAPABILITY response with the
// given list of capability tokens (space-joined verbatim into the untagged
// "* CAPABILITY ..." line), instead of the harness's default hard-coded set
// ("IMAP4rev1 AUTH=PLAIN IDLE UIDPLUS MOVE", which notably does NOT include
// CONDSTORE). This lets capability-degradation tests configure a server
// that DOES advertise an extension like
// CONDSTORE, while every test that doesn't supply this option keeps
// observing the original default set unchanged. Passing an empty/nil slice
// is equivalent to not supplying the option at all.
func WithCapabilities(caps []string) Option {
	return func(s *Server) {
		s.capabilities = caps
	}
}

// DefaultCapabilities is what the harness reports (and any capability
// check below observes) when no WithCapabilities override is supplied --
// callers must hold s.mu.
var DefaultCapabilities = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE"}
