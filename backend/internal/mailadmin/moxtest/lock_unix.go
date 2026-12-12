//go:build unix

package moxtest

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// exclusive holds one of hosts for this test alone until it ends, and returns it:
// the first that no other test holds, or, with all of them held, a random one once
// it is free. go test runs packages at once, and mox stopped answering when several
// packages added and removed accounts on it at the same time; the lock files are
// shared because every package runs in the same tests container.
func exclusive(t *testing.T, hosts []string) string {
	t.Helper()
	files := make([]*os.File, len(hosts))
	for i, host := range hosts {
		f, err := os.OpenFile(filepath.Join(os.TempDir(), "eigenpost-moxtest-"+host+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			closeAll(t, files)
			t.Fatalf("mox lock: %v", err)
		}
		files[i] = f
	}
	held := -1
	for i, f := range files {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			held = i
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			closeAll(t, files)
			t.Fatalf("mox lock: %v", err)
		}
	}
	if held < 0 {
		held = rand.IntN(len(files))
		if err := syscall.Flock(int(files[held].Fd()), syscall.LOCK_EX); err != nil {
			closeAll(t, files)
			t.Fatalf("mox lock: %v", err)
		}
	}
	// Closing the held file releases its lock; the others hold nothing.
	t.Cleanup(func() { closeAll(t, files) })
	return hosts[held]
}

func closeAll(t *testing.T, files []*os.File) {
	t.Helper()
	for _, f := range files {
		if f == nil {
			continue
		}
		if err := f.Close(); err != nil {
			t.Errorf("mox lock: %v", err)
		}
	}
}
