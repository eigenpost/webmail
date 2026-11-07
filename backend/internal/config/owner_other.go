//go:build !unix

package config

import "io/fs"

// ownerOf reports no owner where files have no uid/gid.
func ownerOf(fs.FileInfo) (fileOwner, bool) { return fileOwner{}, false }
