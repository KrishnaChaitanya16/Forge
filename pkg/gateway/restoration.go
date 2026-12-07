package gateway

import (
	"context"
	"errors"
	"sync/atomic"
)

// ErrQueueFull is returned when both the semaphore and the pending queue are full.
var ErrQueueFull = errors.New("restoration queue full")

// RestoreSemaphore bounds concurrent and pending restorations globally.
// It prevents a burst of hibernated environments from saturating node resources.
type RestoreSemaphore struct {
	maxConcurrent int
	maxPending    int
	sem           chan struct{}
	pending       atomic.Int32
}

// NewRestoreSemaphore creates a semaphore with the given concurrency and queue limits.
func NewRestoreSemaphore(maxConcurrent, maxPending int) *RestoreSemaphore {
	return &RestoreSemaphore{
		maxConcurrent: maxConcurrent,
		maxPending:    maxPending,
		sem:           make(chan struct{}, maxConcurrent),
	}
}

// Acquire acquires a restoration slot. It blocks if all slots are busy but the
// queue has room. Returns ErrQueueFull if both the semaphore and queue are full.
// Returns ctx.Err() if the context expires while waiting.
func (s *RestoreSemaphore) Acquire(ctx context.Context) error {
	// Fast path: slot immediately available.
	select {
	case s.sem <- struct{}{}:
		return nil
	default:
	}

	// Slow path: join the pending queue.
	if int(s.pending.Add(1)) > s.maxPending {
		s.pending.Add(-1)
		return ErrQueueFull
	}
	defer s.pending.Add(-1)

	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release frees one restoration slot.
func (s *RestoreSemaphore) Release() {
	<-s.sem
}

// PendingCount returns the number of requests waiting for a slot.
func (s *RestoreSemaphore) PendingCount() int {
	return int(s.pending.Load())
}
