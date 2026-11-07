//go:build unix

package config

import (
	"io/fs"
	"syscall"
)

// ownerOf returns the file's owner and group.
func ownerOf(info fs.FileInfo) (fileOwner, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileOwner{}, false
	}
	return fileOwner{uid: int(st.Uid), gid: int(st.Gid)}, true
}
