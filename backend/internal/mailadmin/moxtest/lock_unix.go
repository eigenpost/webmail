//go:build unix

package moxtest

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// exclusive holds the test network's mox for this test alone until it ends.
// go test runs packages at once, and mox stopped answering when several
// packages added and removed accounts on it at the same time; the lock file
// is shared because every package runs in the same tests container.
func exclusive(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "eigenpost-moxtest.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("mox lock: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("mox lock: %v", err)
	}
	t.Cleanup(func() {
		// Closing the file releases the lock.
		if err := f.Close(); err != nil {
			t.Errorf("mox lock: %v", err)
		}
	})
}
