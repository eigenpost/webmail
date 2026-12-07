package api

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccountLocks_SerializesSameAccount(t *testing.T) {
	t.Parallel()
	locks := NewAccountLocks()
	var inside, maxInside atomic.Int32
	var wg sync.WaitGroup

	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := locks.Lock("acc-1")
			defer unlock()
			n := inside.Add(1)
			for {
				m := maxInside.Load()
				if n <= m || maxInside.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			inside.Add(-1)
		}()
	}
	wg.Wait()

	if got := maxInside.Load(); got != 1 {
		t.Fatalf("max concurrent holders = %d, want 1", got)
	}
}

func TestAccountLocks_DifferentAccountsDoNotBlock(t *testing.T) {
	t.Parallel()
	locks := NewAccountLocks()
	unlockA := locks.Lock("acc-a")
	defer unlockA()

	done := make(chan struct{})
	go func() {
		unlock := locks.Lock("acc-b")
		unlock()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("locking acc-b blocked while acc-a was held")
	}
}
