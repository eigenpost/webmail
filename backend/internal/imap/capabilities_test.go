package imap

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestSession_Capabilities_ReflectsServerAdvertisement proves the
// Capabilities() caching layer (T005) accurately reports whichever
// capability set the connected server advertised via CAPABILITY, including
// CONDSTORE when present and its absence when not, since this is exactly
// what T017's capability-gated fetch branching (research.md §6) will read
// from. This part of the file is fully testable today: Session.Connect and
// Session.Capabilities already exist (T005), and fake_server_test.go's new
// withCapabilities option (added alongside this test) lets a test configure
// a server that advertises CONDSTORE without disturbing any existing test
// that doesn't supply the option (they keep observing the harness's
// original default set, which does NOT include CONDSTORE).
func TestSession_Capabilities_ReflectsServerAdvertisement(t *testing.T) {
	tests := []struct {
		name        string
		serverCaps  []string // nil/empty => fake server's default set
		wantPresent []string
		wantAbsent  []string
	}{
		{
			name:        "default fake server capabilities (no CONDSTORE)",
			serverCaps:  nil,
			wantPresent: []string{"IMAP4REV1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE"},
			wantAbsent:  []string{"CONDSTORE"},
		},
		{
			name:        "server advertises CONDSTORE",
			serverCaps:  []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE", "CONDSTORE"},
			wantPresent: []string{"IMAP4REV1", "IDLE", "UIDPLUS", "MOVE", "CONDSTORE"},
			wantAbsent:  nil,
		},
		{
			name:        "server advertises CONDSTORE only alongside baseline",
			serverCaps:  []string{"IMAP4rev1", "CONDSTORE"},
			wantPresent: []string{"IMAP4REV1", "CONDSTORE"},
			wantAbsent:  []string{"IDLE", "UIDPLUS", "MOVE"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []fakeServerOption
			if len(tt.serverCaps) > 0 {
				opts = append(opts, withCapabilities(tt.serverCaps))
			}
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			caps, err := s.Capabilities(ctx)
			if err != nil {
				t.Fatalf("Capabilities() error = %v, want nil", err)
			}

			for _, want := range tt.wantPresent {
				if !hasCapabilityFold(caps, want) {
					t.Errorf("Capabilities() = %v, missing expected capability %q", caps, want)
				}
			}
			for _, notWant := range tt.wantAbsent {
				if hasCapabilityFold(caps, notWant) {
					t.Errorf("Capabilities() = %v, expected capability %q to be absent", caps, notWant)
				}
			}
		})
	}
}

// hasCapabilityFold reports whether caps contains name using a
// case-insensitive match, since IMAP capability tokens are matched
// case-insensitively per RFC 3501.
func hasCapabilityFold(caps map[string]bool, name string) bool {
	for got := range caps {
		if strings.EqualFold(got, name) {
			return true
		}
	}
	return false
}

// TestListMessages_CondstoreAbsent_DegradesWithoutError proves the spec's
// edge case ("a mail server that doesn't support a given IMAP extension ...
// must degrade gracefully rather than failing outright", spec.md Edge
// Cases; research.md §6: "branch on capability presence and fall back to
// the baseline IMAP4rev1 equivalent rather than failing the request") for
// the CONDSTORE-absent case: against a fake server that does NOT advertise
// CONDSTORE (fake_server_test.go's default CAPABILITY response, unchanged
// by this task), ListMessages must still succeed with correct results,
// proving the missing extension produces a different *internal* fetch path
// (T017: baseline FETCH instead of CONDSTORE CHANGEDSINCE) rather than an
// error surfaced to the caller.
//
// NOTE (2026-07-25): Session.ListMessages does not exist yet (T015), and the
// capability-gated branching itself does not exist yet (T017,
// backend/internal/imap/capabilities.go, called from messages.go). Per
// tasks.md's TDD instruction ("Write these first; they should fail until
// the corresponding implementation task lands"), this test is written now
// against the contract (contracts/engine.go.md's ListMessages signature)
// even though it cannot compile until T015/T017 land — matching the already
// -committed T010/T011 test files' red state. Once T015/T017 land, this
// test's assertion is intentionally limited to "no error, correct results
// against a CONDSTORE-less server" (contracts/engine.go.md does not expose
// which internal fetch strategy was used — see this file's package doc
// comment / the task report for why that's the correct scope for this
// black-box test).
func TestListMessages_CondstoreAbsent_DegradesWithoutError(t *testing.T) {
	messages := []fakeMessage{
		{UID: 2, Subject: "newer", Body: "newer-body", Flags: []string{`\Seen`}},
		{UID: 1, Subject: "older", Body: "older-body"},
	}

	// No withCapabilities option supplied: the fake server advertises its
	// default set, which does not include CONDSTORE (see
	// fake_server_test.go's CAPABILITY handler).
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      uint32(len(messages)),
			Messages:    messages,
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// Sanity: confirm the server this test runs against genuinely doesn't
	// advertise CONDSTORE, so a passing test below is actually exercising
	// the degradation path rather than accidentally testing the
	// CONDSTORE-present branch.
	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if hasCapabilityFold(caps, "CONDSTORE") {
		t.Fatalf("Capabilities() = %v, want CONDSTORE absent for this test's premise", caps)
	}

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil (must degrade gracefully when CONDSTORE is absent, per spec Edge Cases)", err)
	}
	if len(got) != len(messages) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(messages), got)
	}
}

// TestListMessages_CondstorePresent_NoError proves the mirror-image case:
// against a fake server that DOES advertise CONDSTORE, ListMessages must
// also succeed with correct results. Combined with the absent-case test
// above, this shows the public API contract (ListMessages(ctx, folder,
// window) ([]MessageSummary, error)) behaves identically from the caller's
// perspective regardless of which internal fetch path T017 selects — the
// degradation is meant to be invisible to callers except as a possible
// performance difference (research.md §6's "CHANGEDSINCE fetches" are a
// server-side optimization, not a behavior change), so this black-box test
// cannot and should not assert which path was taken; see this task's report
// for the corresponding finding about FetchWindow's shape.
//
// NOTE: same red-until-T015/T017 caveat as
// TestListMessages_CondstoreAbsent_DegradesWithoutError above.
func TestListMessages_CondstorePresent_NoError(t *testing.T) {
	messages := []fakeMessage{
		{UID: 2, Subject: "newer", Body: "newer-body", Flags: []string{`\Seen`}},
		{UID: 1, Subject: "older", Body: "older-body"},
	}

	srv := newFakeIMAPServer(t,
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE", "CONDSTORE"}),
		withFolders([]fakeFolder{
			{
				Name:        "INBOX",
				Delimiter:   "/",
				Attributes:  []string{`\HasNoChildren`},
				UIDValidity: 1,
				Exists:      uint32(len(messages)),
				Messages:    messages,
			},
		}),
	)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if !hasCapabilityFold(caps, "CONDSTORE") {
		t.Fatalf("Capabilities() = %v, want CONDSTORE present for this test's premise", caps)
	}

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	if len(got) != len(messages) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(messages), got)
	}
}
