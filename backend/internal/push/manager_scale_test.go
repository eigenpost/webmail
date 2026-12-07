package push

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// TestManager_ScaleOneWatchPerAccount watches 100 people, one account each,
// through a real hub and pool on the fake server: push adds no connection of
// its own, so each account holds exactly one watching connection, the
// notifier's Inbox watch.
func TestManager_ScaleOneWatchPerAccount(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("opens 100 notifiers")
	}
	const users = 100
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true,
		Messages: []imaptest.Message{{UID: 1, From: []string{"Bob <bob@example.net>"}, Subject: "old", Body: "x", Flags: []string{`\Seen`}}},
	}}), imaptest.WithLiveStatusUIDNext())
	t.Cleanup(srv.Close)
	host, portStr, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	account := func(userID string) imap.SessionConfig {
		return imap.SessionConfig{AccountID: "acct-" + userID, Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: "u", Secret: "p"}
	}

	pcfg := pool.DefaultConfig()
	// Room for whatever the hub asks for, so the count is the hub's own and
	// not the pool's limit.
	pcfg.MaxTotal = 10 * users
	pcfg.Logger = quietLogger()
	p := pool.New(pcfg)

	store := newFakeStore()
	for i := range users {
		store.addDevice(fmt.Sprintf("user-%03d", i), fmt.Sprintf("d%03d", i))
	}
	sender := &fakeSender{gone: map[string]bool{}}
	keys, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, sender, keys, func(ctx context.Context, userID string) (string, string, error) {
		return "en", DetailFull, nil
	}, quietLogger())

	source := func(ctx context.Context, userID string) (live.NotifyChoices, error) {
		return live.NotifyChoices{
			On:       true,
			Accounts: []live.NotifyAccount{{Config: account(userID), Folders: []string{"INBOX"}}},
			Own:      map[string]bool{},
			Resume:   m.ResumeFor(userID),
		}, nil
	}
	// rounds records whose notifier finished a STATUS round: after its first
	// one a notifier opens nothing more until the next, 30 s later.
	var roundsMu sync.Mutex
	rounds := make(map[string]bool)
	progress := func(userID, accountID, folder string, uidValidity, uidNext uint32) {
		roundsMu.Lock()
		rounds[userID] = true
		roundsMu.Unlock()
		m.Progress(userID, accountID, folder, uidValidity, uidNext)
	}
	roundsDone := func() int {
		roundsMu.Lock()
		defer roundsMu.Unlock()
		return len(rounds)
	}
	hub := live.NewHub(live.Config{}, p, quietLogger(), live.WithNotifySource(source), live.WithNotifyProgress(progress))
	t.Cleanup(func() {
		m.Close()
		hub.Close()
		if err := p.Close(context.Background()); err != nil {
			t.Errorf("closing the pool: %v", err)
		}
	})
	m.Start(context.Background(), hub)

	watching := func() (accounts, total, most int) {
		for i := range users {
			_, _, w := p.Stats(account(fmt.Sprintf("user-%03d", i)).AccountID)
			if w > 0 {
				accounts++
			}
			total += w
			most = max(most, w)
		}
		return accounts, total, most
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		accounts, _, _ := watching()
		if accounts == users && srv.IdlingConnections() >= users && roundsDone() == users {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 30 s, %d of %d accounts watched, %d connections idling, %d first rounds done",
				accounts, users, srv.IdlingConnections(), roundsDone())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Every notifier is set up; a short wait catches a stray late opening.
	time.Sleep(200 * time.Millisecond)
	accounts, total, most := watching()
	idling, open := srv.IdlingConnections(), srv.OpenConnections()
	t.Logf("%d users, %d accounts: %d accounts watched, %d watching connections (at most %d per account), %d idling at the server, %d open in all",
		users, users, accounts, total, most, idling, open)
	if accounts != users || total != users || most != 1 || idling != users {
		t.Errorf("watching: %d accounts, %d connections, at most %d per account, %d idling; want %d, %d, 1, %d",
			accounts, total, most, idling, users, users, users)
	}

	// And the pipe works end to end: new mail reaches that person's device.
	srv.AppendFromOutside("INBOX", imaptest.Message{From: []string{"Bob <bob@example.net>"}, Subject: "hello", Body: "x"})
	if n := srv.PushUnilateral("* 2 EXISTS"); n != users {
		t.Errorf("new mail announced on %d connections, want %d", n, users)
	}
	deadline = time.Now().Add(15 * time.Second)
	for len(sender.pushes()) < users {
		if time.Now().After(deadline) {
			t.Fatalf("after new mail, %d of %d devices got a push", len(sender.pushes()), users)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := sender.pushes()[0].payload; got.Title != "Bob" || got.Body != "hello" {
		t.Errorf("push = %+v, want from Bob about hello", got)
	}
}
