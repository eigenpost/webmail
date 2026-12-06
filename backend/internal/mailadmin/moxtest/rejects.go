package moxtest

// SetRejectsMailbox sets the mailbox the account files refused mail in, ""
// for none, as the server's administrator can outside Eigenpost.
func (s *Server) SetRejectsMailbox(accountName, mailbox string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.accounts[accountName]; a != nil {
		a.rejectsMailbox = mailbox
	}
}
