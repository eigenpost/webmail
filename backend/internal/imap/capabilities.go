package imap

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// condstoreCapability is the IMAP capability token (RFC 7162) that gates the
// CHANGEDSINCE/MODSEQ machinery this file branches on.
const condstoreCapability = "CONDSTORE"

// listExtendedCapability is the IMAP capability token (RFC 5258) that gates
// passing a non-nil *imap.ListOptions to Client.List -- per that method's
// own doc comment, "a non-zero options value requires support for IMAP4rev2
// or the LIST-EXTENDED extension". Greenmail (this project's dev/test IMAP
// server) advertises neither, so ListFolders' ReturnSubscribed option
// (folders.go) must be capability-gated the same way selectOptionsFor gates
// CondStore below, rather than always requested.
const listExtendedCapability = "LIST-EXTENDED"

// imap4rev2Capability folds LIST-EXTENDED in, per RFC 9051 -- a server
// advertising IMAP4rev2 supports ListOptions without separately advertising
// LIST-EXTENDED.
const imap4rev2Capability = "IMAP4rev2"

// sortCapability is the IMAP capability token (RFC 5256) that gates issuing
// UID SORT -- ListMessages' cheap-enumerate-then-bounded-fetch path
// (messages.go) branches on this the same way selectOptionsFor/
// fetchOptionsFor branch on CONDSTORE below.
const sortCapability = "SORT"

// sortAvailable reports whether the connected server advertised the SORT
// extension (RFC 5256) during capability discovery. Same "unavailable" ==
// "capability lookup failed" treatment as condstoreAvailable below.
func (s *Session) sortAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, sortCapability)
}

// listExtendedAvailable reports whether the connected server supports
// passing a non-nil *imap.ListOptions to Client.List (RFC 5258 LIST-
// EXTENDED, or IMAP4rev2 which folds it in). Same "unavailable" ==
// "capability lookup failed" treatment as condstoreAvailable.
func (s *Session) listExtendedAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, listExtendedCapability) || hasCapability(caps, imap4rev2Capability)
}

// listStatusAvailable reports whether LIST can return STATUS data inline
// (RFC 5819 LIST-STATUS, or IMAP4rev2 which includes it). It also needs
// LIST-EXTENDED, since the RETURN clause is an extended-LIST option.
func (s *Session) listStatusAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return s.listExtendedAvailable(ctx) && (hasCapability(caps, "LIST-STATUS") || hasCapability(caps, imap4rev2Capability))
}

// partialFetchSafe reports whether partial BODY[...]<offset.size> fetches
// can be used. Greenmail answers them without the space RFC 3501 requires
// between "<offset>" and the literal ("BODY[TEXT]<0>{50}"), which go-imap
// rightly rejects -- failing the whole FETCH. Greenmail is recognized by
// its greeting; every other server gets the byte-limited fetch.
func (s *Session) partialFetchSafe() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !strings.Contains(strings.ToLower(s.greeting), "greenmail")
}

// hasCapability reports whether caps contains name, matched
// case-insensitively per RFC 3501 (capability tokens are case-insensitive).
func hasCapability(caps map[string]bool, name string) bool {
	for got := range caps {
		if strings.EqualFold(got, name) {
			return true
		}
	}
	return false
}

// condstoreAvailable reports whether the connected server advertised
// CONDSTORE (RFC 7162) during capability discovery (T005's Session.Connect).
// Any error here (most commonly: not connected) is treated the same as
// "unavailable" by callers per research.md §6's degrade-gracefully-rather-
// -than-fail instruction, so degradeOnUnsupported below never surfaces a
// capability lookup failure as a hard error on its own.
func (s *Session) condstoreAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, condstoreCapability)
}

// selectOptionsFor returns the *imap.SelectOptions to use for a SELECT/
// EXAMINE against folder, branching on CONDSTORE capability presence per
// research.md §6 ("branch on capability presence and fall back to the
// baseline IMAP4rev1 equivalent rather than failing the request"):
//
//   - CONDSTORE present: request SelectOptions.CondStore so the server
//     enables mod-sequence tracking for the mailbox and returns
//     SelectData.HighestModSeq, which is the prerequisite go-imap/v2 (see
//     `go doc github.com/emersion/go-imap/v2.SelectOptions` /
//     `.FetchOptions`) requires before CHANGEDSINCE/MODSEQ FETCH items can
//     be used on that connection at all.
//   - CONDSTORE absent: nil (baseline SELECT, unchanged from prior
//     behavior), since asking a non-CONDSTORE server for CondStore would
//     get the command rejected rather than gracefully ignored.
//
// NOTE on scope: nothing in the current public Engine contract
// (contracts/engine.go.md's ListMessages(ctx, folder, window)
// ([]MessageSummary, error)) or FetchWindow exposes a caller-facing "only
// messages changed since X" input, so there is no ChangedSince value for
// ListMessages to supply to imap.FetchOptions today. Enabling CondStore on
// SELECT is the full extent of what's meaningfully actionable at this layer
// right now; it is forward-compatible groundwork (a future incremental-sync
// or IDLE-driven caller could supply a since-cursor and reuse this branch
// point without any change to the CONDSTORE-detection logic here) rather
// than a currently-observable behavior change, matching the finding
// documented in capabilities_test.go's ListMessages tests.
func (s *Session) selectOptionsFor(ctx context.Context) *imap.SelectOptions {
	if !s.condstoreAvailable(ctx) {
		s.logger().Debug("imap: CONDSTORE not available; using baseline SELECT", "accountID", s.AccountID)
		return nil
	}
	s.logger().Debug("imap: CONDSTORE available; enabling CondStore on SELECT", "accountID", s.AccountID)
	return &imap.SelectOptions{CondStore: true}
}

// fetchOptionsFor returns the *imap.FetchOptions to issue a FETCH with,
// starting from baseline (the fields the caller actually needs) and
// layering on CONDSTORE-aware additions only when the server advertised
// CONDSTORE (see selectOptionsFor's doc for why SELECT must have already
// opted in with CondStore for any of this to be legal on the wire).
//
// Today that amounts to requesting ModSeq alongside the baseline fields
// when available, which go-imap/v2 accepts for free once CondStore was set
// on SELECT (it costs one extra FETCH data item per message, no additional
// round trip) and costs nothing when unused. It deliberately does NOT set
// ChangedSince: that field requires a "since" mod-sequence value that no
// current caller of ListMessages can supply (see selectOptionsFor's NOTE);
// setting it to a fabricated value here would silently and incorrectly
// filter results rather than being a genuine optimization. When a future
// task introduces a caller-facing since-cursor, it should extend baseline
// here (or thread the value through this function's signature) to set
// ChangedSince only in the CONDSTORE-present branch, falling back to a full
// baseline FETCH otherwise — exactly the degrade-gracefully pattern this
// function already establishes.
func (s *Session) fetchOptionsFor(ctx context.Context, baseline *imap.FetchOptions) *imap.FetchOptions {
	if !s.condstoreAvailable(ctx) {
		return baseline
	}

	options := *baseline
	options.ModSeq = true
	return &options
}
