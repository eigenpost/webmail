// Package version is the webmail's own version, the one it names itself with to mail and
// calendar servers.
package version

import (
	"runtime/debug"
	"strings"
)

// version is set at build time, as in
// go build -ldflags "-X github.com/eigenpost/webmail/backend/internal/version.version=0.9.0".
// Empty, the module version Go recorded in the binary is used, else "dev".
var version string

// Name is how the webmail names itself to servers.
const Name = "Eigenpost webmail"

// String returns the version, without a leading "v".
func String() string {
	if v := strings.TrimSpace(version); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return strings.TrimPrefix(v, "v")
		}
	}
	return "dev"
}

// UserAgent is the User-Agent of the webmail's own HTTP requests to mail servers.
func UserAgent() string {
	return Name + "/" + String()
}
