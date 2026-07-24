package imap

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

// TestFakeServer_Capability proves the fake IMAP server harness itself
// works: it accepts a raw net.Dial connection, sends a greeting, and
// responds to a plaintext "a1 CAPABILITY" command with a "* CAPABILITY ..."
// line followed by a tagged OK. This does not depend on go-imap/v2's client
// (Session isn't implemented yet); it only exercises the wire protocol.
func TestFakeServer_Capability(t *testing.T) {
	srv := newFakeIMAPServer(t)
	defer srv.Close()

	conn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)

	greeting, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read greeting: %v", err)
	}
	if !strings.HasPrefix(greeting, "* OK") {
		t.Fatalf("unexpected greeting: %q", greeting)
	}

	if _, err := conn.Write([]byte("a1 CAPABILITY\r\n")); err != nil {
		t.Fatalf("write CAPABILITY: %v", err)
	}

	capLine, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read capability line: %v", err)
	}
	if !strings.HasPrefix(capLine, "* CAPABILITY") {
		t.Fatalf("expected untagged CAPABILITY response, got %q", capLine)
	}

	tagged, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read tagged response: %v", err)
	}
	if !strings.HasPrefix(tagged, "a1 OK") {
		t.Fatalf("expected tagged OK, got %q", tagged)
	}
}

// TestFakeServer_RejectLogin proves the reject-login mode returns a tagged
// NO for LOGIN, for future ErrReauthRequired-path tests (T008) to build on.
func TestFakeServer_RejectLogin(t *testing.T) {
	srv := newFakeIMAPServer(t, withRejectLogin())
	defer srv.Close()

	conn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatalf("read greeting: %v", err)
	}

	if _, err := conn.Write([]byte("a1 LOGIN user pass\r\n")); err != nil {
		t.Fatalf("write LOGIN: %v", err)
	}

	resp, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read LOGIN response: %v", err)
	}
	if !strings.HasPrefix(resp, "a1 NO") {
		t.Fatalf("expected tagged NO, got %q", resp)
	}
}

// TestFakeServer_HangCommand proves the hang-command mode never responds to
// the configured command, and that Close() unblocks the connection so the
// test doesn't hang the suite. This is the shape T008's cancellation test
// will rely on.
func TestFakeServer_HangCommand(t *testing.T) {
	srv := newFakeIMAPServer(t, withHangCommand("FETCH"))

	conn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatalf("read greeting: %v", err)
	}

	if _, err := conn.Write([]byte("a1 FETCH 1:1 (BODY[])\r\n")); err != nil {
		t.Fatalf("write FETCH: %v", err)
	}

	// Give the server a moment to (not) respond, then confirm no data has
	// arrived yet.
	_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	buf := make([]byte, 1)
	if _, err := conn.Read(buf); err == nil {
		t.Fatalf("expected no response for hung command, but got data")
	}

	// Close() should unblock the server-side hang and let the test finish
	// promptly rather than hanging the suite.
	done := make(chan struct{})
	go func() {
		srv.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("srv.Close() did not return; hang-command connection leaked")
	}
}
