//go:build !unix

package moxtest

import "testing"

// exclusive does nothing where there is no file locking: the test network's
// mox only runs in the Linux tests container.
func exclusive(*testing.T) {}
