package imap

import (
	"strings"

	"github.com/imapio/imapio/backend/internal/imap/imaptest"
)

// The fake IMAP server lives in imaptest so other packages' tests (the
// connection pool, the API handlers) can use it too. These aliases keep
// this package's tests on their original names.
type (
	fakeIMAPServer   = imaptest.Server
	fakeFolder       = imaptest.Folder
	fakeMessage      = imaptest.Message
	fakeServerOption = imaptest.Option
)

var (
	newFakeIMAPServer            = imaptest.NewServer
	withFolders                  = imaptest.WithFolders
	withCapabilities             = imaptest.WithCapabilities
	withRejectLogin              = imaptest.WithRejectLogin
	withHangCommand              = imaptest.WithHangCommand
	withAppendFailure            = imaptest.WithAppendFailure
	withCopyFailure              = imaptest.WithCopyFailure
	withGreeting                 = imaptest.WithGreeting
	withGreenmailFromSearchQuirk = imaptest.WithGreenmailFromSearchQuirk
	withStallMidBody             = imaptest.WithStallMidBody
	defaultFakeCapabilities      = imaptest.DefaultCapabilities
	matchesSet                   = imaptest.MatchesSet
)

// containsFold reports whether list contains value, case-insensitively.
func containsFold(list []string, value string) bool {
	for _, v := range list {
		if strings.EqualFold(v, value) {
			return true
		}
	}
	return false
}
