package imap

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestSession_Capabilities_ReflectsServerAdvertisement proves the
// Capabilities() caching layer accurately reports whichever
// capability set the connected server advertised via CAPABILITY, including
// CONDSTORE when present and its absence when not, since this is exactly
// what the capability-gated fetch branching reads
// from. The harness's withCapabilities option lets a test configure
// a server that advertises CONDSTORE without disturbing any existing test
// that doesn't supply the option (they keep observing the harness's
// original default set, which does NOT include CONDSTORE).
func TestSession_Capabilities_ReflectsServerAdvertisement(t *testing.T) {
	t.Parallel()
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

// TestListMessages_CondstoreAbsent_DegradesWithoutError: a mail server
// that doesn't support an IMAP extension must be served by the baseline
// IMAP4rev1 equivalent rather than failing. Against a fake server that does
// NOT advertise CONDSTORE (the harness's default CAPABILITY response),
// ListMessages must still succeed with correct results: the missing
// extension produces a different *internal* fetch path (baseline FETCH
// instead of CONDSTORE CHANGEDSINCE) rather than an error surfaced to the
// caller. The assertion is limited to "no error, correct results", since
// the Engine interface does not expose which internal fetch strategy was
// used.
func TestListMessages_CondstoreAbsent_DegradesWithoutError(t *testing.T) {
	t.Parallel()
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
// perspective regardless of which internal fetch path is selected — the
// degradation is meant to be invisible to callers except as a possible
// performance difference (CHANGEDSINCE fetches are a server-side
// optimization, not a behavior change), so this black-box test
// cannot and should not assert which path was taken.
func TestListMessages_CondstorePresent_NoError(t *testing.T) {
	t.Parallel()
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
