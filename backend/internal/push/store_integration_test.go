//go:build integration

package push

// Runs against a migrated PostgreSQL named by IMAPIO_TEST_DATABASE_URL, as
// the other store tests do; skips without it.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixture struct {
	pool  *pgxpool.Pool
	store *Store
	auth  *auth.PostgresStore
}

func integrationFixture(t *testing.T) fixture {
	t.Helper()
	dbURL := os.Getenv("IMAPIO_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set IMAPIO_TEST_DATABASE_URL to a migrated PostgreSQL to run the store tests")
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

// newUser makes a user with a primary account, unique to this run.
func (f fixture) newUser(t *testing.T, name string) (userID, accountID string) {
	t.Helper()
	u, a, err := f.auth.CreateUserWithPrimaryAccount(context.Background(), auth.MailAccount{
		IMAPHost:            "imap.example.com",
		IMAPPort:            993,
		IMAPTLSMode:         imap.TLSModeTLS,
		IMAPUsername:        fmt.Sprintf("%s-push-%d", name, time.Now().UnixNano()),
		IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
	}
	return u.ID, a.ID
}

// newSession signs userID in and returns the session's id as push_devices
// refers to it, along with the token that signs it out again.
func (f fixture) newSession(t *testing.T, userID string) (sessionID, token string) {
	t.Helper()
	token = rand.Text()
	err := f.auth.CreateSession(context.Background(), auth.Session{Token: token, UserID: userID, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:]), token
}

func testEncryptor(t *testing.T) *auth.Encryptor {
	t.Helper()
	enc, err := auth.NewEncryptor(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestStore_Integration_Keys(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	enc := testEncryptor(t)

	// Every start races to create the pair; all must come away with the one stored.
	var (
		mu        sync.Mutex
		generated = map[string][]byte{}
		wg        sync.WaitGroup
		pubs      = make([][]byte, 4)
		privs     = make([][]byte, 4)
		errs      = make([]error, 4)
	)
	for i := range pubs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pubs[i], privs[i], errs[i] = f.store.GetOrCreateKeys(ctx, enc, func() ([]byte, []byte, error) {
				pub, priv := []byte(rand.Text()), []byte(rand.Text())
				mu.Lock()
				generated[string(pub)] = priv
				mu.Unlock()
				return pub, priv, nil
			})
		}()
	}
	wg.Wait()
	for i := range pubs {
		if errs[i] != nil {
			t.Fatalf("start %d: %v", i, errs[i])
		}
		if !bytes.Equal(pubs[i], pubs[0]) || !bytes.Equal(privs[i], privs[0]) {
			t.Fatalf("start %d got a different key pair", i)
		}
	}
	// A pair left by an earlier run of this suite is fine; one made here must
	// come back with its own private key.
	if priv, ok := generated[string(pubs[0])]; ok && !bytes.Equal(priv, privs[0]) {
		t.Error("the private key doesn't belong to the public key")
	}

	var sealed []byte
	if err := f.pool.QueryRow(ctx, `SELECT private_key_encrypted FROM push_keys WHERE id = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, privs[0]) {
		t.Error("the private key is stored in the clear")
	}

	again, _, err := f.store.GetOrCreateKeys(ctx, enc, func() ([]byte, []byte, error) {
		t.Error("generated a pair when one was stored")
		return nil, nil, nil
	})
	if err != nil || !bytes.Equal(again, pubs[0]) {
		t.Errorf("second start = %x, %v", again, err)
	}
}

func TestStore_Integration_Devices(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	alice, _ := f.newUser(t, "alice")
	bob, _ := f.newUser(t, "bob")
	aliceSession, _ := f.newSession(t, alice)
	bobSession, bobToken := f.newSession(t, bob)

	run := time.Now().UnixNano()
	phone := fmt.Sprintf("https://fcm.googleapis.com/fcm/send/phone-%d", run)
	laptop := fmt.Sprintf("https://updates.push.services.mozilla.com/wpush/v2/laptop-%d", run)
	key := bytes.Repeat([]byte{4}, 65)
	secret := bytes.Repeat([]byte{5}, 16)

	if err := f.store.Upsert(ctx, alice, aliceSession, phone, key, secret, "https://mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Upsert(ctx, alice, aliceSession, laptop, key, secret, "https://mail.example.com"); err != nil {
		t.Fatal(err)
	}
	devices, err := f.store.ListForUser(ctx, alice)
	if err != nil || len(devices) != 2 || devices[0].Endpoint != phone || devices[1].Endpoint != laptop {
		t.Fatalf("alice's devices = %+v, %v", devices, err)
	}
	d := devices[0]
	if d.UserID != alice || d.SessionID != aliceSession || !bytes.Equal(d.P256dh, key) || !bytes.Equal(d.Auth, secret) ||
		d.Origin != "https://mail.example.com" || d.ID == "" {
		t.Errorf("device = %+v", d)
	}

	// Bob signs in on alice's phone: the subscription is his now, with its new keys.
	newSecret := bytes.Repeat([]byte{6}, 16)
	if err := f.store.Upsert(ctx, bob, bobSession, phone, key, newSecret, "https://mail.example.org"); err != nil {
		t.Fatal(err)
	}
	bobs, err := f.store.ListForUser(ctx, bob)
	if err != nil || len(bobs) != 1 || bobs[0].ID != d.ID || !bytes.Equal(bobs[0].Auth, newSecret) || bobs[0].SessionID != bobSession ||
		bobs[0].Origin != "https://mail.example.org" {
		t.Fatalf("bob's devices = %+v, %v", bobs, err)
	}
	if left, err := f.store.ListForUser(ctx, alice); err != nil || len(left) != 1 || left[0].Endpoint != laptop {
		t.Fatalf("alice's devices after the move = %+v, %v", left, err)
	}

	users, err := f.store.UsersWithDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(users, alice) || !slices.Contains(users, bob) {
		t.Errorf("users with devices = %v, want alice and bob among them", users)
	}

	if err := f.store.MarkSuccess(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	var marked bool
	if err := f.pool.QueryRow(ctx, `SELECT last_success_at IS NOT NULL FROM push_devices WHERE id = $1`, d.ID).Scan(&marked); err != nil || !marked {
		t.Errorf("last success not recorded: %v, %v", marked, err)
	}

	// Alice can't remove bob's device, and is told what she still has.
	if remaining, err := f.store.DeleteForUser(ctx, alice, phone); err != nil || remaining != 1 {
		t.Errorf("alice deleting bob's endpoint = %d, %v; want 1 left", remaining, err)
	}
	if remaining, err := f.store.DeleteForUser(ctx, alice, laptop); err != nil || remaining != 0 {
		t.Errorf("alice deleting her laptop = %d, %v; want 0 left", remaining, err)
	}
	if remaining, err := f.store.DeleteForUser(ctx, alice, laptop); err != nil || remaining != 0 {
		t.Errorf("deleting an unknown endpoint = %d, %v", remaining, err)
	}

	// Signing out takes the session's devices with it.
	if err := f.auth.DeleteSession(ctx, bobToken); err != nil {
		t.Fatal(err)
	}
	if left, err := f.store.ListForUser(ctx, bob); err != nil || len(left) != 0 {
		t.Errorf("bob's devices after signing out = %+v, %v", left, err)
	}

	// The push service says an endpoint is gone.
	if err := f.store.Upsert(ctx, alice, aliceSession, laptop, key, secret, "https://mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteEndpoint(ctx, laptop); err != nil {
		t.Fatal(err)
	}
	if left, err := f.store.ListForUser(ctx, alice); err != nil || len(left) != 0 {
		t.Errorf("alice's devices after gone = %+v, %v", left, err)
	}
}

func TestStore_Integration_FolderState(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	alice, account := f.newUser(t, "alice")

	if err := f.store.SaveFolderState(ctx, alice, account, "INBOX", 7, 42); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveFolderState(ctx, alice, account, "Work", 4294967295, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveFolderState(ctx, alice, account, "INBOX", 7, 50); err != nil {
		t.Fatal(err)
	}
	got, err := f.store.LoadFolderState(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]FolderState{"INBOX": {7, 50}, "Work": {4294967295, 1}}
	if len(got) != 1 || len(got[account]) != 2 || got[account]["INBOX"] != want["INBOX"] || got[account]["Work"] != want["Work"] {
		t.Errorf("folder state = %v, want %v under %s", got, want, account)
	}

	// A position not saved for over a day is no longer resumed from.
	if _, err := f.pool.Exec(ctx, `UPDATE push_folder_state SET updated_at = now() - interval '25 hours' WHERE account_id = $1 AND folder = 'Work'`, account); err != nil {
		t.Fatal(err)
	}
	got, err = f.store.LoadFolderState(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[account]) != 1 || got[account]["INBOX"] != want["INBOX"] {
		t.Errorf("folder state with Work a day old = %v, want only INBOX", got)
	}

	other, _ := f.newUser(t, "bob")
	if got, err := f.store.LoadFolderState(ctx, other); err != nil || len(got) != 0 {
		t.Errorf("bob's folder state = %v, %v", got, err)
	}
}

func TestStore_Integration_Reauth(t *testing.T) {
	f := integrationFixture(t)
	ctx := context.Background()
	_, account := f.newUser(t, "alice")

	if seen, err := f.store.ReauthRecorded(ctx, account); err != nil || seen {
		t.Fatalf("before = %v, %v", seen, err)
	}
	if recorded, err := f.store.RecordReauth(ctx, account); err != nil || !recorded {
		t.Fatalf("first record = %v, %v", recorded, err)
	}
	if recorded, err := f.store.RecordReauth(ctx, account); err != nil || recorded {
		t.Fatalf("second record = %v, %v; want already recorded", recorded, err)
	}
	if seen, err := f.store.ReauthRecorded(ctx, account); err != nil || !seen {
		t.Fatalf("after = %v, %v", seen, err)
	}
	if err := f.store.ClearReauth(ctx, account); err != nil {
		t.Fatal(err)
	}
	if recorded, err := f.store.RecordReauth(ctx, account); err != nil || !recorded {
		t.Errorf("record after clear = %v, %v", recorded, err)
	}
}
