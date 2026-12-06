package setup

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memStore keeps the state in memory, with a lock standing in for the row's.
type memStore struct {
	mu     sync.Mutex
	state  *State
	users  []string
	admins []string
}

func (m *memStore) Load(context.Context) (State, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return State{}, false, nil
	}
	return *m.state, true, nil
}

func (m *memStore) Init(_ context.Context, step string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		m.state = &State{Step: step}
	}
	return nil
}

func (m *memStore) People(context.Context) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users) > 0, len(m.admins) > 0, nil
}

func (m *memStore) SetCode(_ context.Context, hash []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.CodeHash = hash
	return nil
}

func (m *memStore) Advance(_ context.Context, from []string, to, server string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(from, m.state.Step) {
		return false, nil
	}
	m.state.Step = to
	if server != "" {
		m.state.Server = server
	}
	return true, nil
}

func (m *memStore) Claim(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !beforeAdministrator(m.state.Step) || len(m.admins) > 0 {
		return ErrDone
	}
	m.admins = append(m.admins, userID)
	m.state.Step = StepSignIn
	return nil
}

func (m *memStore) Finish(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Step, m.state.CodeHash = StepDone, nil
	return nil
}

var codeLine = regexp.MustCompile(`setupCode=([A-Z0-9-]+)`)

func start(t *testing.T, store *memStore, dir string, opts ...Option) (*Service, string) {
	t.Helper()
	var logs bytes.Buffer
	s, err := Start(context.Background(), store, dir, slog.New(slog.NewTextHandler(&logs, nil)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	m := codeLine.FindStringSubmatch(logs.String())
	if m == nil {
		return s, ""
	}
	return s, m[1]
}

// A fresh install starts at the code, logged and written beside the data,
// readable by the server alone; a restart replaces it.
func TestStartFresh(t *testing.T) {
	dir := t.TempDir()
	store := &memStore{}
	s, code := start(t, store, dir)
	if !s.Needed() || store.state.Step != StepCode {
		t.Fatalf("step = %s", store.state.Step)
	}
	if !regexp.MustCompile(`^[A-Z0-9]{4}(-[A-Z0-9]{4}){5}$`).MatchString(code) {
		t.Fatalf("code = %q", code)
	}
	path := filepath.Join(dir, CodeFile)
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) != code {
		t.Fatalf("code file = %q, %v", data, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("code file mode = %v, %v", info.Mode(), err)
	}
	if bytes.Contains(store.state.CodeHash, []byte(code)) {
		t.Error("the plain code is kept")
	}
	if !s.CheckCode(code) || !s.CheckCode(strings.ToLower(strings.ReplaceAll(code, "-", " "))) || s.CheckCode("AAAA-AAAA-AAAA-AAAA-AAAA-AAAA") {
		t.Error("CheckCode")
	}

	again, next := start(t, store, dir)
	if next == "" || next == code || again.CheckCode(code) || !again.CheckCode(next) {
		t.Error("a restart doesn't replace the code")
	}
}

// An install that had people before this version never sees setup, and an
// administrator that appears another way ends it.
func TestStartExisting(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, CodeFile), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &memStore{users: []string{"user-1"}}
	s, code := start(t, store, dir)
	if s.Needed() || code != "" || store.state.Step != StepDone {
		t.Fatalf("an existing install: step %s, code %q", store.state.Step, code)
	}
	if _, err := os.Stat(filepath.Join(dir, CodeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old code file stays")
	}

	fresh := &memStore{}
	s, _ = start(t, fresh, dir)
	fresh.admins = []string{"user-1"}
	st, err := s.State(context.Background())
	if err != nil || st.Step != StepDone || s.Needed() {
		t.Errorf("with an administrator: %+v, %v", st, err)
	}
}

func TestCookie(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := &memStore{}
	s, _ := start(t, store, t.TempDir(), WithClock(func() time.Time { return now }))
	value, expires := s.Cookie()
	if !expires.Equal(now.Add(CookieLife)) || !s.ValidCookie(value) {
		t.Fatalf("a new cookie: %s %v", value, expires)
	}
	for _, bad := range []string{"", "x", value + "x", "9999999999." + strings.SplitN(value, ".", 2)[1]} {
		if s.ValidCookie(bad) {
			t.Errorf("%q passes", bad)
		}
	}
	now = now.Add(CookieLife)
	if s.ValidCookie(value) {
		t.Error("an expired cookie passes")
	}
	now = now.Add(-time.Minute)
	if err := s.Finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.ValidCookie(value) || s.CheckCode("anything") {
		t.Error("the cookie or code works after setup")
	}
}

// The steps move on in order; one already past is left alone.
func TestSteps(t *testing.T) {
	ctx := context.Background()
	store := &memStore{}
	s, _ := start(t, store, t.TempDir())
	if err := s.CodeGiven(ctx); err != nil || store.state.Step != StepServer {
		t.Fatalf("code: %s, %v", store.state.Step, err)
	}
	if err := s.ChooseServer(ctx, ServerExisting); err != nil || store.state.Step != StepAdministrator || store.state.Server != ServerExisting {
		t.Fatalf("server: %+v, %v", store.state, err)
	}
	// Choosing again, as after going back, is fine.
	if err := s.ChooseServer(ctx, ServerBundled); err != nil || store.state.Server != ServerBundled {
		t.Fatalf("server again: %+v, %v", store.state, err)
	}
	if err := s.SignInSet(ctx); err != nil || store.state.Step != StepAdministrator {
		t.Fatalf("signin early: %s, %v", store.state.Step, err)
	}
	err := s.Administrator(ctx, func(context.Context) (string, error) { return "user-1", nil }, func(context.Context) {})
	if err != nil || store.state.Step != StepSignIn || !slices.Equal(store.admins, []string{"user-1"}) {
		t.Fatalf("administrator: %+v, %v", store.state, err)
	}
	if err := s.ChooseServer(ctx, ServerExisting); !errors.Is(err, ErrDone) {
		t.Errorf("server after the administrator: %v", err)
	}
	// The hosts before the sign-in step leave setup where it is.
	if finished, err := s.HostsSet(ctx); err != nil || finished || store.state.Step != StepSignIn {
		t.Fatalf("hosts early: %s, %v, %v", store.state.Step, finished, err)
	}
	if err := s.SignInSet(ctx); err != nil || store.state.Step != StepHosts {
		t.Fatalf("signin: %s, %v", store.state.Step, err)
	}
	cookie, _ := s.Cookie()
	// The hosts are the last step: setup ends there.
	if finished, err := s.HostsSet(ctx); err != nil || !finished {
		t.Fatalf("hosts: %v, %v", finished, err)
	}
	if store.state.Step != StepDone || store.state.CodeHash != nil || s.Needed() {
		t.Fatalf("after the hosts: %+v", store.state)
	}
	if s.ValidCookie(cookie) {
		t.Error("the cookie still works")
	}
	if finished, err := s.HostsSet(ctx); finished || !errors.Is(err, ErrDone) {
		t.Errorf("hosts again: %v, %v", finished, err)
	}
	if err := s.Finish(ctx); !errors.Is(err, ErrDone) {
		t.Errorf("finish after the hosts: %v", err)
	}
}

// Finish still ends a setup that hasn't reached its last step.
func TestFinishEarly(t *testing.T) {
	ctx := context.Background()
	store := &memStore{}
	s, code := start(t, store, t.TempDir())
	if err := s.Finish(ctx); err != nil || s.Needed() || s.CheckCode(code) {
		t.Fatalf("finish: %v", err)
	}
	if err := s.Finish(ctx); !errors.Is(err, ErrDone) {
		t.Errorf("finish twice: %v", err)
	}
}

// A setup an earlier version left at the brand step, no longer a step, is
// done when the server starts.
func TestOldBrandStepIsDone(t *testing.T) {
	dir := t.TempDir()
	store := &memStore{state: &State{Step: "brand", Server: ServerBundled, CodeHash: []byte("old")}, users: []string{"user-1"}, admins: []string{"user-1"}}
	if err := os.WriteFile(filepath.Join(dir, CodeFile), []byte("OLD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, code := start(t, store, dir)
	if s.Needed() || code != "" || store.state.Step != StepDone || store.state.CodeHash != nil {
		t.Fatalf("state = %+v, code %q", store.state, code)
	}
	st, err := s.State(context.Background())
	if err != nil || st.Step != StepDone || st.Server != ServerBundled {
		t.Errorf("State = %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dir, CodeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the code file is left: %v", err)
	}
}

// Two setups at the administrator step at once: one makes its administrator,
// the other is turned away before making anything.
func TestAdministratorRace(t *testing.T) {
	store := &memStore{}
	s, _ := start(t, store, t.TempDir())
	if err := s.ChooseServer(context.Background(), ServerBundled); err != nil {
		t.Fatal(err)
	}
	var made atomic.Int32
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.Administrator(context.Background(), func(context.Context) (string, error) {
				made.Add(1)
				time.Sleep(5 * time.Millisecond)
				return "user-" + string(rune('a'+i)), nil
			}, func(context.Context) {})
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrDone):
			t.Errorf("err = %v", err)
		}
	}
	if won != 1 || made.Load() != 1 || len(store.admins) != 1 {
		t.Errorf("%d won, %d made, admins %v", won, made.Load(), store.admins)
	}
}

// When another server process claims first, the loser's sign-in is undone.
func TestAdministratorLostClaim(t *testing.T) {
	store := &memStore{}
	s, _ := start(t, store, t.TempDir())
	undone := false
	err := s.Administrator(context.Background(), func(context.Context) (string, error) {
		store.mu.Lock()
		store.admins = append(store.admins, "elsewhere")
		store.mu.Unlock()
		return "user-1", nil
	}, func(context.Context) { undone = true })
	if !errors.Is(err, ErrDone) || !undone {
		t.Errorf("err = %v, undone %v", err, undone)
	}
	failed := errors.New("no")
	s2, _ := start(t, &memStore{}, t.TempDir())
	if err := s2.Administrator(context.Background(), func(context.Context) (string, error) { return "", failed }, func(context.Context) {}); !errors.Is(err, failed) {
		t.Errorf("a failed sign-in: %v", err)
	}
	if !s2.Needed() {
		t.Error("a failed sign-in ended setup")
	}
}

// An install whose first administrator is named outright starts with setup
// done, as an unattended one; one already in setup keeps it.
func TestStartBootstrapAdmin(t *testing.T) {
	store := &memStore{}
	s, code := start(t, store, t.TempDir(), WithBootstrapAdmin())
	if s.Needed() || code != "" {
		t.Errorf("setup with a named administrator: step %s", store.state.Step)
	}
	inSetup := &memStore{state: &State{Step: StepServer}}
	s, _ = start(t, inSetup, t.TempDir(), WithBootstrapAdmin())
	if !s.Needed() {
		t.Error("a setup under way ended")
	}
}
