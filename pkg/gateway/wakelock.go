package gateway

import (
	"sync"
)

// wakeLock deduplicates concurrent restore requests for the same environment.
// The first caller acquires the lock and triggers the restore.
// All subsequent callers block on the same channel until the restore completes.
//
// Critical ordering: close the channel WHILE holding the mutex, then delete the
// entry. Deleting first opens a window where a new caller creates its own entry
// and starts a second concurrent restoration.
type wakeLock struct {
	mu      sync.Mutex
	entries map[string]chan error // key: environment name
}

func newWakeLock() *wakeLock {
	return &wakeLock{entries: make(map[string]chan error)}
}

// acquire returns (ch, true) if this caller owns the wake (must trigger restore).
// returns (ch, false) if another caller already owns it (must wait on ch).
func (w *wakeLock) acquire(envName string) (ch chan error, owner bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if ch, ok := w.entries[envName]; ok {
		return ch, false // already in progress, join the wait
	}
	ch = make(chan error, 1)
	w.entries[envName] = ch
	return ch, true
}

// release closes the channel (waking all waiters) and removes the entry.
// Must be called by the owner after the restore attempt completes.
func (w *wakeLock) release(envName string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	ch, ok := w.entries[envName]
	if !ok {
		return
	}
	if err != nil {
		ch <- err
	}
	close(ch) // wake all waiters
	delete(w.entries, envName)
}
