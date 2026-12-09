package sieve

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func poolContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func closePool(t *testing.T, p *Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// waitFor polls cond until it holds or a second passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Every operation, called one after another and from many goroutines at once, goes over the
// one connection, signed in once.
func TestPoolOneConnectionForManyCalls(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{"eigenpost": "keep;"}, "eigenpost"))
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	ctx := poolContext(t)
	cfg := testSieveConfig(srv.Addr())

	if _, err := p.Capabilities(ctx, cfg); err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	ext, err := p.Extensions(ctx, cfg)
	if err != nil || !ext.Has("fileinto") {
		t.Fatalf("Extensions = %v, %v", ext, err)
	}
	if err := p.PutScript(ctx, cfg, "other", "keep;"); err != nil {
		t.Fatalf("PutScript: %v", err)
	}
	if got, err := p.GetScript(ctx, cfg, "other"); err != nil || got.Content != "keep;" {
		t.Fatalf("GetScript = %+v, %v", got, err)
	}
	if err := p.SetActive(ctx, cfg, "other"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if err := p.DeleteScript(ctx, cfg, "eigenpost"); err != nil {
		t.Fatalf("DeleteScript: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() {
			if _, err := p.ListScripts(ctx, cfg); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("ListScripts: %v", err)
	}
	if accepted, open := srv.connections(); accepted != 1 || open != 1 {
		t.Errorf("connections = %d taken, %d open; want 1, 1", accepted, open)
	}
}

// A server's refusal (NO) leaves the connection in use; it isn't a dropped connection.
func TestPoolKeepsTheConnectionAfterARefusal(t *testing.T) {
	srv := newFakeSieveServer(t, withPutRejection("bad", "syntax error"))
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	ctx := poolContext(t)
	cfg := testSieveConfig(srv.Addr())

	var rejectedErr *ScriptRejected
	if err := p.PutScript(ctx, cfg, "bad", "nonsense"); !errors.As(err, &rejectedErr) {
		t.Fatalf("PutScript = %v, want ScriptRejected", err)
	}
	if _, err := p.ListScripts(ctx, cfg); err != nil {
		t.Fatalf("ListScripts: %v", err)
	}
	if accepted, _ := srv.connections(); accepted != 1 {
		t.Errorf("connections taken = %d, want 1", accepted)
	}
}

// A connection unused for Idle is closed, and the next call opens a new one.
func TestPoolClosesIdleConnections(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()
	p := &Pool{Idle: 50 * time.Millisecond}
	defer closePool(t, p)
	ctx := poolContext(t)
	cfg := testSieveConfig(srv.Addr())

	if _, err := p.ListScripts(ctx, cfg); err != nil {
		t.Fatalf("ListScripts: %v", err)
	}
	waitFor(t, "the idle connection to close", func() bool {
		_, open := srv.connections()
		return open == 0
	})
	if _, err := p.ListScripts(ctx, cfg); err != nil {
		t.Fatalf("ListScripts after idle: %v", err)
	}
	if accepted, open := srv.connections(); accepted != 2 || open != 1 {
		t.Errorf("connections = %d taken, %d open; want 2, 1", accepted, open)
	}
}

// A connection the server dropped while it waited is reopened once and the call made again,
// whether the server hung up silently or said BYE first.
func TestPoolReopensADroppedConnection(t *testing.T) {
	for _, bye := range []bool{false, true} {
		name := "silent"
		if bye {
			name = "bye"
		}
		t.Run(name, func(t *testing.T) {
			srv := newFakeSieveServer(t, withSieveScripts(map[string]string{"eigenpost": "keep;"}, ""))
			defer srv.Close()
			p := &Pool{}
			defer closePool(t, p)
			ctx := poolContext(t)
			cfg := testSieveConfig(srv.Addr())

			if _, err := p.ListScripts(ctx, cfg); err != nil {
				t.Fatalf("ListScripts: %v", err)
			}
			srv.hangUp(bye)
			waitFor(t, "the server to hang up", func() bool {
				_, open := srv.connections()
				return open == 0
			})
			got, err := p.ListScripts(ctx, cfg)
			if err != nil || len(got) != 1 {
				t.Fatalf("ListScripts after the drop = %+v, %v", got, err)
			}
			if accepted, open := srv.connections(); accepted != 2 || open != 1 {
				t.Errorf("connections = %d taken, %d open; want 2, 1", accepted, open)
			}
		})
	}
}

// A connection opened during the call isn't retried: a server that fails a fresh connection
// fails the call.
func TestPoolDoesNotRetryAFreshConnection(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveFloodCommand("LISTSCRIPTS", `"x"`))
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	cfg := testSieveConfig(srv.Addr())

	var unavailable *ErrUnavailable
	if _, err := p.ListScripts(poolContext(t), cfg); !errors.As(err, &unavailable) {
		t.Fatalf("ListScripts = %v, want ErrUnavailable", err)
	}
	if accepted, _ := srv.connections(); accepted != 1 {
		t.Errorf("connections taken = %d, want 1", accepted)
	}
}

// Different credentials never share a connection, and an account whose credentials change
// gets a new connection signed in with them, its old one closed.
func TestPoolKeepsCredentialsApart(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	ctx := poolContext(t)

	alice := testSieveConfig(srv.Addr())
	alice.AccountID, alice.Username, alice.Secret = "alice", "alice@example.com", "alice-pass"
	bob := alice
	bob.AccountID, bob.Username, bob.Secret = "bob", "bob@example.com", "bob-pass"

	for _, cfg := range []SieveConfig{alice, bob, alice, bob} {
		if _, err := p.ListScripts(ctx, cfg); err != nil {
			t.Fatalf("ListScripts(%s): %v", cfg.AccountID, err)
		}
	}
	if accepted, open := srv.connections(); accepted != 2 || open != 2 {
		t.Fatalf("connections = %d taken, %d open; want 2, 2", accepted, open)
	}

	alice.Secret = "alice-new-pass"
	if _, err := p.ListScripts(ctx, alice); err != nil {
		t.Fatalf("ListScripts with new credentials: %v", err)
	}
	srv.mu.Lock()
	plain := string(srv.plain)
	srv.mu.Unlock()
	if plain != "\x00alice@example.com\x00alice-new-pass" {
		t.Errorf("signed in with %q, want the new credentials", plain)
	}
	waitFor(t, "the old connection to close", func() bool {
		_, open := srv.connections()
		return open == 2
	})
	if accepted, _ := srv.connections(); accepted != 3 {
		t.Errorf("connections taken = %d, want 3", accepted)
	}

	// No account: the credentials alone decide.
	anonymous := bob
	anonymous.AccountID = ""
	other := anonymous
	other.Secret = "other-pass"
	for _, cfg := range []SieveConfig{anonymous, other} {
		if _, err := p.ListScripts(ctx, cfg); err != nil {
			t.Fatalf("ListScripts: %v", err)
		}
	}
	if accepted, _ := srv.connections(); accepted != 5 {
		t.Errorf("connections taken = %d, want 5", accepted)
	}
}

// A wrong password fails the call and keeps nothing open.
func TestPoolKeepsNoConnectionAfterARefusedSignIn(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveAuthReject())
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)

	var reauth *ErrReauthRequired
	if _, err := p.ListScripts(poolContext(t), testSieveConfig(srv.Addr())); !errors.As(err, &reauth) {
		t.Fatalf("ListScripts = %v, want ErrReauthRequired", err)
	}
	waitFor(t, "no connection left open", func() bool {
		_, open := srv.connections()
		return open == 0
	})
	p.mu.Lock()
	n := len(p.entries)
	p.mu.Unlock()
	if n != 0 {
		t.Errorf("entries = %d, want 0", n)
	}
}

// A caller whose context ends while another holds the account's connection gives up without
// waiting; a cancelled command's connection is not kept.
func TestPoolWaitingHonoursTheContext(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveHangCommand("LISTSCRIPTS"))
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	cfg := testSieveConfig(srv.Addr())

	holding, cancelHolding := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.ListScripts(holding, cfg)
		done <- err
	}()
	waitFor(t, "the first call to connect", func() bool {
		accepted, _ := srv.connections()
		return accepted == 1
	})
	// Let the first call reach its command.
	time.Sleep(50 * time.Millisecond)

	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.ListScripts(short, cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting call = %v, want its deadline", err)
	}
	cancelHolding()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("holding call = %v, want canceled", err)
	}
	// The fake server keeps its side of a hung command open; the pool must not reuse its own.
	if err := p.PutScript(poolContext(t), cfg, "eigenpost", "keep;"); err != nil {
		t.Fatalf("PutScript: %v", err)
	}
	if accepted, _ := srv.connections(); accepted != 2 {
		t.Errorf("connections taken = %d, want 2: the cancelled one was reused", accepted)
	}
}

// Close closes every connection, and the pool takes no more calls.
func TestPoolCloseClosesAll(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()
	p := &Pool{}
	ctx := poolContext(t)
	for _, id := range []string{"alice", "bob", "carol"} {
		cfg := testSieveConfig(srv.Addr())
		cfg.AccountID = id
		if _, err := p.ListScripts(ctx, cfg); err != nil {
			t.Fatalf("ListScripts(%s): %v", id, err)
		}
	}
	if _, open := srv.connections(); open != 3 {
		t.Fatalf("open connections = %d, want 3", open)
	}
	closePool(t, p)
	waitFor(t, "every connection to close", func() bool {
		_, open := srv.connections()
		return open == 0
	})
	var unavailable *ErrUnavailable
	if _, err := p.ListScripts(ctx, testSieveConfig(srv.Addr())); !errors.As(err, &unavailable) {
		t.Errorf("ListScripts after Close = %v, want ErrUnavailable", err)
	}
}

// CloseAccount closes that account's connection only.
func TestPoolCloseAccount(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()
	p := &Pool{}
	defer closePool(t, p)
	ctx := poolContext(t)
	alice, bob := testSieveConfig(srv.Addr()), testSieveConfig(srv.Addr())
	alice.AccountID, bob.AccountID = "alice", "bob"
	for _, cfg := range []SieveConfig{alice, bob} {
		if _, err := p.ListScripts(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.CloseAccount(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "alice's connection to close", func() bool {
		_, open := srv.connections()
		return open == 1
	})
	if _, err := p.ListScripts(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if accepted, _ := srv.connections(); accepted != 2 {
		t.Errorf("connections taken = %d, want 2: bob's was kept", accepted)
	}
}
