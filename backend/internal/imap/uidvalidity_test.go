package imap

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// selectedValidity reads s.selectedUIDValidity under s.mu.
func selectedValidity(s *Session) (string, uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedFolder, s.selectedUIDValidity
}

func uidValidityFolders() []fakeFolder {
	return []fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true},
		{Name: "Archive", Delimiter: "/", UIDValidity: 3, RealFetch: true},
	}
}

func TestSession_SelectRecordsUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders(uidValidityFolders()))

	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}
	if folder, v := selectedValidity(s); folder != "INBOX" || v != 7 {
		t.Fatalf("after SELECT INBOX: (folder, uidValidity) = (%q, %d), want (INBOX, 7)", folder, v)
	}

	// Already selected: no fresh SELECT, the recorded value is kept.
	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) again error = %v", err)
	}
	if _, v := selectedValidity(s); v != 7 {
		t.Fatalf("after a no-op reselect: uidValidity = %d, want 7", v)
	}

	s.ResetSelection()
	if folder, v := selectedValidity(s); folder != "" || v != 0 {
		t.Fatalf("after ResetSelection: (folder, uidValidity) = (%q, %d), want (\"\", 0)", folder, v)
	}
}

func TestSession_ReselectRecordsChangedUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(uidValidityFolders()))

	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}
	if !srv.SetUIDValidity("INBOX", 8) {
		t.Fatal("SetUIDValidity(INBOX) = false, want true")
	}
	if _, err := s.selectFolder(ctx, "Archive"); err != nil {
		t.Fatalf("selectFolder(Archive) error = %v", err)
	}
	if folder, v := selectedValidity(s); folder != "Archive" || v != 3 {
		t.Fatalf("after SELECT Archive: (folder, uidValidity) = (%q, %d), want (Archive, 3)", folder, v)
	}
	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}
	if folder, v := selectedValidity(s); folder != "INBOX" || v != 8 {
		t.Fatalf("after reselecting INBOX: (folder, uidValidity) = (%q, %d), want (INBOX, 8)", folder, v)
	}
}

func TestSession_BodyFetchSelectRecordsUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	folders := uidValidityFolders()
	folders[1].Messages = []fakeMessage{{UID: 1, Subject: "one", Body: "hello"}}
	_, s := connectFakeSession(t, ctx, withFolders(folders))

	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}
	rc, _, err := s.FetchBodyPart(ctx, "Archive", 1, 0, "1")
	if err != nil {
		t.Fatalf("FetchBodyPart(Archive, 1) error = %v", err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("reading the body: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("body Close() error = %v", err)
	}
	if folder, v := selectedValidity(s); folder != "Archive" || v != 3 {
		t.Fatalf("after a body fetch from Archive: (folder, uidValidity) = (%q, %d), want (Archive, 3)", folder, v)
	}
}

func TestSession_CheckUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders(uidValidityFolders()))

	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}

	if err := s.checkUIDValidity(0); err != nil {
		t.Errorf("checkUIDValidity(0) = %v, want nil (not sent by the client)", err)
	}
	if err := s.checkUIDValidity(7); err != nil {
		t.Errorf("checkUIDValidity(7) = %v, want nil (matches)", err)
	}

	err := s.checkUIDValidity(6)
	var changed *ErrUIDValidityChanged
	if !errors.As(err, &changed) {
		t.Fatalf("checkUIDValidity(6) = %v, want *ErrUIDValidityChanged", err)
	}
	if changed.Folder != "INBOX" || changed.Want != 6 || changed.Got != 7 {
		t.Errorf("ErrUIDValidityChanged = %+v, want {Folder: INBOX, Want: 6, Got: 7}", *changed)
	}
}
