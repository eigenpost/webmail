package imap

import (
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// gmailCapability is advertised only by Gmail / Google Workspace IMAP. Gmail
// stores every message submitted over authenticated SMTP in "[Gmail]/Sent
// Mail" itself (specs/009-drafts-backend research.md §9).
const gmailCapability = "X-GM-EXT-1"

// microsoftSentFilingHosts are IMAP hosts whose provider (Microsoft 365 /
// Outlook.com) saves mail submitted over authenticated SMTP to Sent Items by
// itself. Microsoft advertises no capability for this, so a host list is the
// only reliable signal (research.md §9); extend it here if another such
// provider turns up. Matched case-insensitively against Session.Host.
var microsoftSentFilingHosts = []string{
	"outlook.office365.com",
	"imap-mail.outlook.com",
	"outlook.office.com",
}

// ServerFilesSentMail reports whether the provider stores submitted mail in
// Sent by itself. Implements Engine.ServerFilesSentMail.
func (s *Session) ServerFilesSentMail(ctx context.Context) (bool, error) {
	for _, h := range microsoftSentFilingHosts {
		if strings.EqualFold(strings.TrimSuffix(s.Host, "."), h) {
			return true, nil
		}
	}

	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false, err
	}
	return hasCapability(caps, gmailCapability), nil
}

// SaveSentCopy stores raw in the Sent folder (created if missing) as read.
// Implements Engine.SaveSentCopy. The new UID isn't needed by any caller,
// so no Message-ID fallback search is made.
func (s *Session) SaveSentCopy(ctx context.Context, raw []byte) error {
	folder, err := s.EnsureSpecialFolder(ctx, SpecialFolderSent)
	if err != nil {
		return fmt.Errorf("imap: save sent copy: %w", err)
	}

	if _, err := s.appendMessage(ctx, folder, raw, []imap.Flag{imap.FlagSeen}, ""); err != nil {
		// Re-resolve next time, in case the cached Sent folder is gone.
		s.forgetSpecialFolder(SpecialFolderSent)
		return fmt.Errorf("imap: save sent copy: %w", err)
	}

	s.logger().Debug("imap: saved sent copy", "accountID", s.AccountID, "folder", folder)
	return nil
}
