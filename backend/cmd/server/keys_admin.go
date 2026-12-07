package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// ensureKeyset makes the keyset when it doesn't exist yet, as `keys init`
// does, so a new install needs no command before its first start. It returns
// where the keyset is.
func ensureKeyset(logger *slog.Logger) (string, error) {
	path := secrets.Path()
	if path == "" {
		return "", fmt.Errorf("neither %s nor %s is set", secrets.KeysetFileEnvVar, secrets.DataDirEnvVar)
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("keyset file %s can't be read: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("keyset folder: %w", err)
	}
	var out bytes.Buffer
	if err := keysInit(path, &out); err != nil {
		return "", err
	}
	// keysInit prints "raw <id>" and "primary <id>": ids, never keys.
	attrs := []any{"path", path}
	for line := range strings.Lines(out.String()) {
		if name, id, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			attrs = append(attrs, name, id)
		}
	}
	logger.Info("keyset created; back it up with the database", attrs...)
	return path, nil
}

// dataDir is where the server keeps its own files: EIGENPOST_DATA_DIR, else the
// keyset's folder.
func dataDir(keysetPath string) string {
	if dir := os.Getenv(secrets.DataDirEnvVar); dir != "" {
		return dir
	}
	return filepath.Dir(keysetPath)
}

// keyManager shows the keyset's keys and rotates them while the server runs.
type keyManager struct {
	path    string
	keyring *secrets.Keyring
	pool    *pgxpool.Pool
	logger  *slog.Logger
	// jobs ends with the server, and a rotation with it; a later rotation
	// picks up where it stopped.
	jobs context.Context

	// pass seals every stored secret with the primary key once; nil means
	// keysRotate against the pool. Tests stand in their own.
	pass func(ctx context.Context) error

	mu        sync.Mutex
	resealing bool
	// failed holds that the last pass stopped before finishing, so the page
	// can say so after the log line has scrolled away. A new rotation clears it.
	failed bool
	// again asks the running rotation to go round once more, for a key added
	// while it ran.
	again bool
}

// record notes when each key was first seen: the keyset keeps no dates.
func (k *keyManager) record(ctx context.Context) error {
	for _, id := range keysetIDs(k.keyring.Handle()) {
		if _, err := k.pool.Exec(ctx, `INSERT INTO keyset_keys (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, int64(id)); err != nil {
			return fmt.Errorf("keys: record: %w", err)
		}
	}
	return nil
}

func keysetIDs(h *keyset.Handle) []uint32 {
	var out []uint32
	for i := range h.Len() {
		if e, err := h.Entry(i); err == nil {
			out = append(out, e.KeyID())
		}
	}
	return out
}

// List implements api.KeysAdmin: every key, oldest first.
func (k *keyManager) List(ctx context.Context) ([]api.KeyInfo, error) {
	if err := k.record(ctx); err != nil {
		return nil, err
	}
	rows, err := k.pool.Query(ctx, `SELECT id, created_at FROM keyset_keys`)
	if err != nil {
		return nil, fmt.Errorf("keys: list: %w", err)
	}
	created := map[uint32]time.Time{}
	var id int64
	var at time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &at}, func() error {
		created[uint32(id)] = at
		return nil
	}); err != nil {
		return nil, fmt.Errorf("keys: list: %w", err)
	}
	primary := k.keyring.PrimaryID()
	out := []api.KeyInfo{}
	for _, id := range keysetIDs(k.keyring.Handle()) {
		out = append(out, api.KeyInfo{ID: secrets.FormatKeyID(id), CreatedAt: created[id], Active: id == primary})
	}
	return out, nil
}

// Resealing implements api.KeysAdmin.
func (k *keyManager) Resealing() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.resealing
}

// ResealFailed reports whether the last resealing pass stopped before
// finishing, leaving some secrets sealed with an older key.
func (k *keyManager) ResealFailed() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.failed
}

// Rotate implements api.KeysAdmin: a new primary key in the keyset file and
// in use at once, then every stored secret sealed with it in the background.
// The file is read afresh, so a key added with `keys add` meanwhile stays.
func (k *keyManager) Rotate(ctx context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	h, err := secrets.ReadFile(k.path)
	if err != nil {
		return "", err
	}
	m := keyset.NewManagerFromHandle(h)
	id, err := secrets.AddPrimary(m)
	if err != nil {
		return "", err
	}
	next, err := m.Handle()
	if err != nil {
		return "", fmt.Errorf("keys: %w", err)
	}
	if err := secrets.ReplaceFile(k.path, next); err != nil {
		return "", err
	}
	if err := k.keyring.Replace(next); err != nil {
		return "", err
	}
	if err := k.record(ctx); err != nil {
		k.logger.Warn("keys: the new key's date wasn't kept", "error", err)
	}
	k.logger.Info("keys: new primary key; resealing stored secrets", "primary", secrets.FormatKeyID(id))
	k.startResealLocked()
	return secrets.FormatKeyID(id), nil
}

// startResealLocked clears an earlier failure and starts a pass, or asks the
// running one to go round again. k.mu must be held.
func (k *keyManager) startResealLocked() {
	k.failed = false
	if k.resealing {
		k.again = true
		return
	}
	k.resealing = true
	go k.reseal()
}

// runPass runs one resealing pass, logging what it reports.
func (k *keyManager) runPass() error {
	if k.pass != nil {
		return k.pass(k.jobs)
	}
	var out bytes.Buffer
	err := keysRotate(k.jobs, k.pool, k.keyring, rotateBatch, &out, nil)
	scanner := bufio.NewScanner(&out)
	for scanner.Scan() {
		k.logger.Info("keys: " + scanner.Text())
	}
	return err
}

// reseal seals every stored secret with the primary key, as `keys rotate`
// does, until no rotation asks for another round.
func (k *keyManager) reseal() {
	for {
		err := k.runPass()
		if err != nil {
			k.logger.Error("keys: resealing stopped; rotate again to finish", "error", err)
		}
		k.mu.Lock()
		if err == nil && k.again {
			k.again = false
			k.mu.Unlock()
			continue
		}
		k.resealing, k.again = false, false
		k.failed = err != nil
		k.mu.Unlock()
		return
	}
}
