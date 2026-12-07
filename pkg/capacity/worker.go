package capacity

import (
	"context"
	"fmt"
	"sync"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// priorityRank maps priority strings to eviction order — lower = evicted first.
var priorityRank = map[string]int{
	v1alpha1.PriorityLow:    0,
	v1alpha1.PriorityNormal: 1,
	v1alpha1.PriorityHigh:   2,
	v1alpha1.PriorityPinned: 3,
}

type admitRequest struct {
	envName  string
	priority string
	reply    chan error
}

type slotQuery struct {
	reply chan bool
}

// Worker is the single goroutine that owns all capacity decisions.
// All public methods are goroutine-safe.
type Worker struct {
	client    client.Client
	maxActive int

	admitCh   chan admitRequest
	queryCh   chan slotQuery
	releaseCh chan string

	// mu is unused at runtime but kept so the struct satisfies go vet's
	// "copied lock" check if someone embeds Worker.
	mu sync.Mutex //nolint:unused
}

// NewWorker creates a Worker. Call Run in a goroutine before using Admit/Release.
func NewWorker(c client.Client, maxActive int) *Worker {
	return &Worker{
		client:    c,
		maxActive: maxActive,
		admitCh:   make(chan admitRequest),
		queryCh:   make(chan slotQuery),
		releaseCh: make(chan string),
	}
}

// Run is the single-goroutine event loop. Cancel ctx to stop.
func (w *Worker) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-w.admitCh:
			req.reply <- w.admitOne(ctx, req.envName, req.priority)
		case q := <-w.queryCh:
			active, err := w.countActive(ctx, "")
			q.reply <- err == nil && active < w.maxActive
		case name := <-w.releaseCh:
			_ = name // CRD state already changed; reconciler handles the rest
		}
	}
}

// Admit blocks until a slot is available or ctx expires.
// Implements capacity.Admitter.
func (w *Worker) Admit(ctx context.Context, envName, priority string) error {
	reply := make(chan error, 1)
	select {
	case w.admitCh <- admitRequest{envName: envName, priority: priority, reply: reply}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// HasFreeSlot is advisory — reserves nothing, used by predictive wake.
// Implements capacity.Admitter.
func (w *Worker) HasFreeSlot(ctx context.Context) (bool, error) {
	reply := make(chan bool, 1)
	select {
	case w.queryCh <- slotQuery{reply: reply}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case ok := <-reply:
		return ok, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Release frees a slot. Called on every transition out of ACTIVE/RESTORING.
// Implements capacity.Admitter.
func (w *Worker) Release(envName string) {
	select {
	case w.releaseCh <- envName:
	default:
		// Non-blocking: if Run is busy the slot is already gone from the CRD state.
	}
}

// ── internal helpers (all called from the Run goroutine only) ──────────────

func (w *Worker) admitOne(ctx context.Context, envName, priority string) error {
	// The requester is excluded: it may already be PROVISIONING (it is re-admitted
	// while waiting), and counting it against itself would cap capacity at N-1.
	active, err := w.countActive(ctx, envName)
	if err != nil {
		return fmt.Errorf("count active environments: %w", err)
	}
	if active < w.maxActive {
		return nil
	}

	victim, err := w.pickEvictionVictim(ctx, priority)
	if err != nil {
		return fmt.Errorf("pick eviction victim: %w", err)
	}
	if victim == nil {
		return fmt.Errorf("capacity limit reached: all %d active environments are pinned", w.maxActive)
	}

	return w.patchState(ctx, victim, v1alpha1.StateWarmHibernated, "evicted to make room for "+envName)
}

// countActive counts environments consuming a capacity slot, ignoring exclude.
//
// An environment still PROVISIONING only holds resources once its namespace
// exists. One that is merely waiting for a slot has none, and counting it would
// let two waiting environments block each other while a slot is actually free.
func (w *Worker) countActive(ctx context.Context, exclude string) (int, error) {
	var list v1alpha1.EnvironmentList
	if err := w.client.List(ctx, &list); err != nil {
		return 0, err
	}
	n := 0
	for _, env := range list.Items {
		if env.Name == exclude {
			continue
		}
		switch env.Status.LifecycleState {
		case v1alpha1.StateActive, v1alpha1.StateRestoring:
			n++
		case v1alpha1.StateProvisioning:
			if env.Status.NamespaceName != "" {
				n++
			}
		}
	}
	return n, nil
}

// pickEvictionVictim returns the lowest-priority, least-recently-used active
// environment that is not pinned and has lower priority than the requester.
// Returns nil if no such candidate exists.
func (w *Worker) pickEvictionVictim(ctx context.Context, requesterPriority string) (*v1alpha1.Environment, error) {
	var list v1alpha1.EnvironmentList
	if err := w.client.List(ctx, &list); err != nil {
		return nil, err
	}

	requesterRank := priorityRank[requesterPriority]
	var victim *v1alpha1.Environment

	for i := range list.Items {
		env := &list.Items[i]
		if env.Status.LifecycleState != v1alpha1.StateActive {
			continue
		}
		p := env.Spec.Lifecycle.Priority
		if p == v1alpha1.PriorityPinned {
			continue
		}
		rank := priorityRank[p]
		if rank >= requesterRank {
			continue // never evict equal or higher priority
		}
		if victim == nil {
			victim = env
			continue
		}
		victimRank := priorityRank[victim.Spec.Lifecycle.Priority]
		if rank < victimRank {
			victim = env
		} else if rank == victimRank {
			// Tie-break: oldest activity first
			if env.Status.LastActivityAt != nil && victim.Status.LastActivityAt != nil {
				if env.Status.LastActivityAt.Before(victim.Status.LastActivityAt) {
					victim = env
				}
			}
		}
	}
	return victim, nil
}

func (w *Worker) patchState(ctx context.Context, env *v1alpha1.Environment, state v1alpha1.LifecycleState, msg string) error {
	patch := client.MergeFrom(env.DeepCopy())
	now := metav1.Now()
	env.Status.LifecycleState = state
	env.Status.Message = msg
	env.Status.LastActivityAt = &now
	return w.client.Status().Patch(ctx, env, patch)
}
