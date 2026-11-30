package mailadmin_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
)

// The client never has two calls at mox at once, whatever its callers do:
// mox stopped answering under concurrent administration calls in testing.
func TestMoxCallsDoNotOverlap(t *testing.T) {
	var inFlight, most, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		now := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			old := most.Load()
			if now <= old || most.CompareAndSwap(old, now) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		function := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		out := `{"result":null}`
		switch function {
		case "LoginPrep":
			out = `{"result":"t"}`
		case "Login":
			out = `{"result":"csrf"}`
		case "Domains":
			out = `{"result":[]}`
		case "CheckDomain":
			out = `{"result":{}}`
		}
		if _, err := io.WriteString(w, out); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	m := newMox(t, srv.URL+"/admin/", moxtest.Password)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			var err error
			switch i % 3 {
			case 0:
				_, err = m.Domains(ctx)
			case 1:
				_, err = m.CheckDomain(ctx, "example.org")
			default:
				err = m.ChangePassword(ctx, "alice@example.org", "Current-password-1", "Next-password-2")
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d calls were at the server at once, want 1", most.Load())
	}
	if calls.Load() < 12 {
		t.Errorf("only %d calls reached the server", calls.Load())
	}
}

// A caller waiting its turn gives up when its context ends.
func TestMoxWaitingCallEndsWithItsContext(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := `{"result":"t"}`
		if strings.HasSuffix(r.URL.Path, "/Domains") {
			arrived <- struct{}{}
			<-release
			out = `{"result":[]}`
		}
		if _, err := io.WriteString(w, out); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	m := newMox(t, srv.URL+"/admin/", moxtest.Password)

	first := make(chan error, 1)
	go func() {
		_, err := m.Domains(context.Background())
		first <- err
	}()
	<-arrived
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.DomainRecords(ctx, "example.org"); !isUnavailableErr(err) {
		t.Errorf("waiting call: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("first call: %v", err)
	}
}
