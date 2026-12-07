//go:build integration

package schedule

// Runs against a migrated PostgreSQL named by EIGENPOST_TEST_DATABASE_URL, as
// the other store tests do; skips without it. Every test makes its own user
// and account and looks only at their rows, so rows left by earlier runs
// don't matter.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixture struct {
	pool  *pgxpool.Pool
	store *Store
	auth  *auth.PostgresStore
}

func integrationFixture(t *testing.T) fixture {
	t.Helper()
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a migrated PostgreSQL to run the store tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("pool.Ping: %v", err)
	}
	t.Cleanup(pool.Close)
	return fixture{pool: pool, store: NewStore(pool), auth: auth.NewPostgresStore(pool)}
}

// newAccount makes a user with a primary account, unique to this run.
func (f fixture) newAccount(t *testing.T, name string) (userID, accountID string) {
	t.Helper()
	u, a, err := f.auth.CreateUserWithPrimaryAccount(context.Background(), auth.MailAccount{
		IMAPHost:            "imap.example.com",
		IMAPPort:            993,
		IMAPTLSMode:         imap.TLSModeTLS,
		IMAPUsername:        fmt.Sprintf("%s-schedule-%d", name, time.Now().UnixNano()),
		IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
	}
	return u.ID, a.ID
}

// insert schedules accountID's message uid for sendAt.
func (f fixture) insert(t *testing.T, userID, accountID string, uid uint32, sendAt time.Time) Scheduled {
	t.Helper()
	s, err := f.store.Insert(context.Background(), Scheduled{
		UserID: userID, AccountID: accountID, Folder: "Scheduled", UIDValidity: 3, UID: uid, SendAt: sendAt,
	})
	if err != nil {
		t.Fatalf("Insert(uid %d): %v", uid, err)
	}
	return s
}

// ofAccount keeps the rows of accountID.
func ofAccount(rows []Scheduled, accountID string) []Scheduled {
	var out []Scheduled
	for _, r := range rows {
		if r.AccountID == accountID {
			out = append(out, r)
		}
	}
	return out
}

func uids(rows []Scheduled) []uint32 {
	out := make([]uint32, len(rows))
	for i, r := range rows {
		out[i] = r.UID
	}
	return out
}

func TestStore_Integration_InsertGetList(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	_, otherAccount := f.newAccount(t, "bob")

	base := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	got, err := f.store.Insert(ctx, Scheduled{
		UserID: userID, AccountID: accountID, Folder: "Scheduled", UIDValidity: 3, UID: 12, SendAt: base.Add(2 * time.Minute),
		Origin: &Origin{Folder: "INBOX", UID: 40, UIDValidity: 9, Kind: "reply"},
	})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got.ID == "" || got.State != StateWaiting || got.Failure != "" || got.Attempts != 0 ||
		!got.NextAttemptAt.Equal(got.SendAt) || !got.ClaimedAt.IsZero() || got.CreatedAt.IsZero() {
		t.Errorf("Insert = %+v, want a fresh waiting row due at its send time", got)
	}
	f.insert(t, userID, accountID, 11, base.Add(3*time.Minute))
	f.insert(t, userID, accountID, 13, base.Add(time.Minute))
	f.insert(t, userID, otherAccount, 12, base)

	if _, err := f.store.Insert(ctx, Scheduled{
		UserID: userID, AccountID: accountID, Folder: "Scheduled", UIDValidity: 3, UID: 12, SendAt: base,
	}); err == nil {
		t.Error("Insert of the same message twice: no error")
	}

	one, err := f.store.GetByUID(ctx, accountID, 12)
	if err != nil {
		t.Fatalf("GetByUID: %v", err)
	}
	want := Origin{Folder: "INBOX", UID: 40, UIDValidity: 9, Kind: "reply"}
	if one.ID != got.ID || one.UIDValidity != 3 || one.Folder != "Scheduled" || !one.SendAt.Equal(base.Add(2*time.Minute)) ||
		one.Origin == nil || *one.Origin != want {
		t.Errorf("GetByUID = %+v (origin %+v), want the inserted row", one, one.Origin)
	}
	if _, err := f.store.GetByUID(ctx, accountID, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByUID(missing) err = %v, want ErrNotFound", err)
	}

	list, err := f.store.ListByAccount(ctx, accountID)
	if err != nil {
		t.Fatalf("ListByAccount: %v", err)
	}
	if got := uids(list); fmt.Sprint(got) != "[13 12 11]" {
		t.Errorf("ListByAccount uids = %v, want [13 12 11], earliest first", got)
	}
	if list[0].Origin != nil {
		t.Errorf("row without an origin has origin %+v", list[0].Origin)
	}
}

func TestStore_Integration_ClaimDue(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()

	f.insert(t, userID, accountID, 1, now.Add(-time.Minute))
	f.insert(t, userID, accountID, 2, now.Add(-2*time.Minute))
	f.insert(t, userID, accountID, 3, now.Add(time.Minute))

	claimed, err := f.store.ClaimDue(ctx, now, 1000)
	if err != nil {
		t.Fatalf("ClaimDue: %v", err)
	}
	mine := ofAccount(claimed, accountID)
	if got := uids(mine); fmt.Sprint(got) != "[2 1]" {
		t.Fatalf("ClaimDue uids = %v, want the due ones [2 1], earliest first", got)
	}
	for _, r := range mine {
		if r.State != StateSending || !r.ClaimedAt.Equal(now.Truncate(time.Microsecond)) {
			t.Errorf("claimed row %d: state %q claimed at %v, want sending at %v", r.UID, r.State, r.ClaimedAt, now)
		}
	}
	again, err := f.store.ClaimDue(ctx, now, 1000)
	if err != nil {
		t.Fatalf("ClaimDue again: %v", err)
	}
	if mine := ofAccount(again, accountID); len(mine) != 0 {
		t.Errorf("second ClaimDue took %v again", uids(mine))
	}

	// A retried row comes back only once its next attempt is due.
	if err := f.store.Retry(ctx, mine[0].ID, now.Add(5*time.Minute), 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	early, err := f.store.ClaimDue(ctx, now.Add(4*time.Minute), 1000)
	if err != nil {
		t.Fatalf("ClaimDue early: %v", err)
	}
	if got := uids(ofAccount(early, accountID)); fmt.Sprint(got) != "[3]" {
		t.Errorf("ClaimDue before the retry is due = %v, want [3]", got)
	}
	late, err := f.store.ClaimDue(ctx, now.Add(6*time.Minute), 1000)
	if err != nil {
		t.Fatalf("ClaimDue late: %v", err)
	}
	if mine := ofAccount(late, accountID); len(mine) != 1 || mine[0].UID != 2 || mine[0].Attempts != 1 {
		t.Errorf("ClaimDue after the retry is due = %+v, want uid 2 with 1 attempt", mine)
	}
}

// Two schedulers claiming at the same time never both take a row.
func TestStore_Integration_ClaimDueOnce(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()
	const n = 40
	for uid := uint32(1); uid <= n; uid++ {
		f.insert(t, userID, accountID, uid, now.Add(-time.Duration(uid)*time.Second))
	}

	var (
		mu      sync.Mutex
		claims  = make(map[uint32]int)
		wg      sync.WaitGroup
		errs    = make(chan error, 2)
		started = make(chan struct{})
	)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-started
			for {
				rows, err := f.store.ClaimDue(ctx, now, 3)
				if err != nil {
					errs <- err
					return
				}
				mine := ofAccount(rows, accountID)
				if len(rows) == 0 {
					return
				}
				mu.Lock()
				for _, r := range mine {
					claims[r.UID]++
				}
				mu.Unlock()
			}
		}()
	}
	close(started)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("ClaimDue: %v", err)
	}
	if len(claims) != n {
		t.Errorf("%d rows claimed, want %d", len(claims), n)
	}
	for uid, count := range claims {
		if count != 1 {
			t.Errorf("uid %d claimed %d times", uid, count)
		}
	}
}

func TestStore_Integration_ClaimOne(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()
	f.insert(t, userID, accountID, 5, now.Add(time.Hour))

	got, err := f.store.ClaimOne(ctx, accountID, 5, now)
	if err != nil {
		t.Fatalf("ClaimOne: %v", err)
	}
	if got.State != StateSending || got.UID != 5 {
		t.Errorf("ClaimOne = %+v, want uid 5 sending", got)
	}
	if _, err := f.store.ClaimOne(ctx, accountID, 5, now); !errors.Is(err, ErrBusy) {
		t.Errorf("ClaimOne on a sending row err = %v, want ErrBusy", err)
	}
	if _, err := f.store.ClaimOne(ctx, accountID, 6, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("ClaimOne on no row err = %v, want ErrNotFound", err)
	}

	// A failed row can be sent again on request, and loses its failure.
	if err := f.store.MarkFailed(ctx, got.ID, FailureUncertain); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	again, err := f.store.ClaimOne(ctx, accountID, 5, now)
	if err != nil {
		t.Fatalf("ClaimOne on a failed row: %v", err)
	}
	if again.State != StateSending || again.Failure != "" {
		t.Errorf("ClaimOne on a failed row = %+v, want sending without a failure", again)
	}

	// A row a scheduler has just claimed is busy for send now too.
	f.insert(t, userID, accountID, 7, now.Add(-time.Minute))
	if _, err := f.store.ClaimDue(ctx, now, 1000); err != nil {
		t.Fatalf("ClaimDue: %v", err)
	}
	if _, err := f.store.ClaimOne(ctx, accountID, 7, now); !errors.Is(err, ErrBusy) {
		t.Errorf("ClaimOne on a row the scheduler took err = %v, want ErrBusy", err)
	}
}

func TestStore_Integration_Outcomes(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()
	row := f.insert(t, userID, accountID, 1, now.Add(time.Hour))

	// Outcomes apply only to a row being sent.
	if err := f.store.MarkFailed(ctx, row.ID, FailureRejected); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkFailed on a waiting row err = %v, want ErrNotFound", err)
	}
	if err := f.store.Retry(ctx, row.ID, now, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("Retry on a waiting row err = %v, want ErrNotFound", err)
	}

	if _, err := f.store.ClaimOne(ctx, accountID, 1, now); err != nil {
		t.Fatalf("ClaimOne: %v", err)
	}
	if err := f.store.MarkFailed(ctx, row.ID, FailureAuth); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	failed, err := f.store.GetByUID(ctx, accountID, 1)
	if err != nil {
		t.Fatalf("GetByUID: %v", err)
	}
	if failed.State != StateFailed || failed.Failure != FailureAuth || !failed.ClaimedAt.IsZero() {
		t.Errorf("after MarkFailed = %+v, want failed with auth", failed)
	}

	if _, err := f.store.ClaimOne(ctx, accountID, 1, now); err != nil {
		t.Fatalf("ClaimOne: %v", err)
	}
	if err := f.store.MarkSent(ctx, row.ID); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	list, err := f.store.ListByAccount(ctx, accountID)
	if err != nil {
		t.Fatalf("ListByAccount: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("ListByAccount after MarkSent = %v, want a sent row hidden", uids(list))
	}
	if _, err := f.store.ClaimOne(ctx, accountID, 1, now); !errors.Is(err, ErrBusy) {
		t.Errorf("ClaimOne on a sent row err = %v, want ErrBusy", err)
	}
	if err := f.store.Delete(ctx, row.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := f.store.Delete(ctx, row.ID); err != nil {
		t.Errorf("Delete of a deleted row: %v", err)
	}
	if _, err := f.store.GetByUID(ctx, accountID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByUID after Delete err = %v, want ErrNotFound", err)
	}
	if err := f.store.MarkSent(ctx, row.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkSent on a deleted row err = %v, want ErrNotFound", err)
	}
}

// A row left sending by a scheduler that stopped becomes uncertain, and a
// late retry from that scheduler can't put it back.
func TestStore_Integration_RecoverStale(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()

	f.insert(t, userID, accountID, 1, now.Add(-time.Hour))
	f.insert(t, userID, accountID, 2, now.Add(-time.Hour))
	f.insert(t, userID, accountID, 3, now.Add(-time.Hour))
	stale, err := f.store.ClaimOne(ctx, accountID, 1, now.Add(-20*time.Minute))
	if err != nil {
		t.Fatalf("ClaimOne(1): %v", err)
	}
	if _, err := f.store.ClaimOne(ctx, accountID, 2, now.Add(-time.Minute)); err != nil {
		t.Fatalf("ClaimOne(2): %v", err)
	}

	recovered, err := f.store.RecoverStale(ctx, now.Add(-10*time.Minute))
	if err != nil {
		t.Fatalf("RecoverStale: %v", err)
	}
	mine := ofAccount(recovered, accountID)
	if len(mine) != 1 || mine[0].UID != 1 || mine[0].State != StateFailed || mine[0].Failure != FailureUncertain {
		t.Fatalf("RecoverStale = %+v, want only uid 1, failed as uncertain", mine)
	}

	if err := f.store.Retry(ctx, stale.ID, now, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("Retry on a recovered row err = %v, want ErrNotFound", err)
	}
	if err := f.store.MarkFailed(ctx, stale.ID, FailureUnreachable); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkFailed on a recovered row err = %v, want ErrNotFound", err)
	}
	list, err := f.store.ListByAccount(ctx, accountID)
	if err != nil {
		t.Fatalf("ListByAccount: %v", err)
	}
	states := make(map[uint32]string)
	for _, r := range list {
		states[r.UID] = string(r.State) + "/" + string(r.Failure)
	}
	if fmt.Sprint(states) != "map[1:failed/uncertain 2:sending/ 3:waiting/]" {
		t.Errorf("states after recovery = %v", states)
	}
	if again, err := f.store.ClaimDue(ctx, now, 1000); err != nil {
		t.Fatalf("ClaimDue: %v", err)
	} else if got := uids(ofAccount(again, accountID)); fmt.Sprint(got) != "[3]" {
		t.Errorf("ClaimDue after recovery = %v, want only the waiting [3]", got)
	}
}

func TestStore_Integration_DeleteByUID(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	now := time.Now()
	f.insert(t, userID, accountID, 1, now.Add(time.Hour))
	f.insert(t, userID, accountID, 2, now.Add(time.Hour))

	got, err := f.store.DeleteByUID(ctx, accountID, 1)
	if err != nil {
		t.Fatalf("DeleteByUID: %v", err)
	}
	if got.UID != 1 || got.Folder != "Scheduled" || got.UIDValidity != 3 {
		t.Errorf("DeleteByUID = %+v, want the deleted row", got)
	}
	if _, err := f.store.DeleteByUID(ctx, accountID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteByUID again err = %v, want ErrNotFound", err)
	}

	if _, err := f.store.ClaimOne(ctx, accountID, 2, now); err != nil {
		t.Fatalf("ClaimOne: %v", err)
	}
	if _, err := f.store.DeleteByUID(ctx, accountID, 2); !errors.Is(err, ErrBusy) {
		t.Errorf("DeleteByUID on a sending row err = %v, want ErrBusy", err)
	}
	if _, err := f.store.GetByUID(ctx, accountID, 2); err != nil {
		t.Errorf("sending row gone after a refused delete: %v", err)
	}
}

// Removing the account removes its schedules.
func TestStore_Integration_AccountCascade(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	userID, accountID := f.newAccount(t, "alice")
	f.insert(t, userID, accountID, 1, time.Now().Add(time.Hour))

	if _, err := f.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if _, err := f.store.GetByUID(ctx, accountID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByUID after the user is gone err = %v, want ErrNotFound", err)
	}
}
