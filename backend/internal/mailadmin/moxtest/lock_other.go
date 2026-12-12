//go:build !unix

package moxtest

import "testing"

// exclusive returns the first host where there is no file locking: the test
// network's mox only runs in the Linux tests container.
func exclusive(_ *testing.T, hosts []string) string { return hosts[0] }
