package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

// waitResealed waits for the background pass to end.
func waitResealed(t *testing.T, k *keyManager) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for k.Resealing() {
		if time.Now().After(deadline) {
			t.Fatal("resealing never ended")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestKeysResealFailedKeptUntilRotatedAgain(t *testing.T) {
	results := make(chan error)
	k := &keyManager{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		jobs:   t.Context(),
		pass:   func(context.Context) error { return <-results },
	}

	k.mu.Lock()
	k.startResealLocked()
	k.mu.Unlock()
	results <- errors.New("connection lost")
	waitResealed(t, k)
	if !k.ResealFailed() {
		t.Fatal("a pass that stopped early isn't reported")
	}

	k.mu.Lock()
	k.startResealLocked()
	k.mu.Unlock()
	if k.ResealFailed() {
		t.Fatal("rotating again kept the old failure")
	}
	if !k.Resealing() {
		t.Fatal("rotating again started no pass")
	}
	results <- nil
	waitResealed(t, k)
	if k.ResealFailed() {
		t.Fatal("a finished pass is reported as failed")
	}
}
