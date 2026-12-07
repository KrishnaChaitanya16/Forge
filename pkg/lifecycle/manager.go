// Package lifecycle drives time-based state transitions: inactivity hibernation and TTL expiry.
package lifecycle

import (
	"context"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	"github.com/KrishnaChaitanya16/Forge/pkg/util"
)

// DefaultInterval is the evaluation tick.
const DefaultInterval = 60 * time.Second

// allStates is every lifecycle state, so gauges for empty states reset to zero.
var allStates = []v1alpha1.LifecycleState{
	v1alpha1.StateProvisioning, v1alpha1.StateActive, v1alpha1.StateWarmHibernated,
	v1alpha1.StateDeepHibernated, v1alpha1.StateRestoring, v1alpha1.StateTerminating,
	v1alpha1.StateTerminated, v1alpha1.StateProvisioningFailed, v1alpha1.StateRestorationFailed,
}

// Manager evaluates every Environment on a fixed tick and patches lifecycleState.
// The operator then performs the actual work for the new state.
type Manager struct {
	client   client.Client
	interval time.Duration
	now      func() time.Time
}

// NewManager returns a Manager ticking every interval (DefaultInterval if zero).
func NewManager(c client.Client, interval time.Duration) *Manager {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Manager{client: c, interval: interval, now: time.Now}
}

// Start implements manager.Runnable, so the manager can run under controller-runtime.
func (m *Manager) Start(ctx context.Context) error {
	m.Run(ctx)
	return nil
}

// NeedLeaderElection makes the tick run only on the elected leader.
func (m *Manager) NeedLeaderElection() bool { return true }

// Run blocks, evaluating every interval until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Evaluate(ctx)
		}
	}
}

// Evaluate runs one pass over all environments, then publishes the state gauges
// (a by-product of the list already being done).
func (m *Manager) Evaluate(ctx context.Context) {
	log := ctrl.LoggerFrom(ctx)
	list := &v1alpha1.EnvironmentList{}
	if err := m.client.List(ctx, list); err != nil {
		log.Error(err, "list environments")
		return
	}
	counts := map[v1alpha1.LifecycleState]float64{}
	for i := range list.Items {
		env := &list.Items[i]
		counts[env.Status.LifecycleState]++
		m.evaluateOne(ctx, env)
	}
	for _, s := range allStates {
		metrics.SetEnvironmentsByState(string(s), counts[s])
	}
}

func (m *Manager) evaluateOne(ctx context.Context, env *v1alpha1.Environment) {
	now := m.now()
	state := env.Status.LifecycleState

	// Hard TTL overrides everything, including pinned.
	if state != v1alpha1.StateTerminating && state != v1alpha1.StateTerminated &&
		env.DeletionTimestamp.IsZero() &&
		env.Status.ExpiresAt != nil && now.After(env.Status.ExpiresAt.Time) {
		m.patchState(ctx, env, v1alpha1.StateTerminating, "TTL expired")
		return
	}

	// A warm-hibernated environment escalates to deep hibernation once it has been
	// idle past the deep threshold. Without this it would stay warm until its TTL.
	if state == v1alpha1.StateWarmHibernated {
		m.maybeDeepen(ctx, env, now)
		return
	}

	// Only ACTIVE environments are evaluated for the remaining inactivity rules.
	if state != v1alpha1.StateActive {
		return
	}
	// Pinned is expressed solely through Priority — one source of truth.
	if env.Spec.Lifecycle.Priority == v1alpha1.PriorityPinned {
		return
	}
	// The operator already refused to hibernate this one; re-requesting every tick
	// would flap it between ACTIVE and WARM_HIBERNATED forever.
	if env.Status.HibernationBlocked {
		return
	}

	// A predictive wake is speculative: it must not hold a slot for the full idle
	// window if the reviewer never arrived. Runs BEFORE the grace-period check,
	// which would otherwise mask a shorter PredictiveWakeTTL.
	if env.Status.RestorationTrigger == v1alpha1.TriggerPredictive && env.Status.RestoredAt != nil {
		arrived := env.Status.LastActivityAt != nil &&
			env.Status.LastActivityAt.Time.After(env.Status.RestoredAt.Time)
		if arrived {
			metrics.RecordPredictiveWake("hit")
			m.clearPredictiveTrigger(ctx, env)
		} else {
			if now.Sub(env.Status.RestoredAt.Time) > util.ParseDuration(env.Spec.Lifecycle.PredictiveWakeTTL) {
				metrics.RecordPredictiveWake("miss")
				m.patchState(ctx, env, v1alpha1.StateWarmHibernated, "predictive wake expired with no traffic")
			}
			return
		}
	}

	// Grace period after a restore, so the tick cannot re-hibernate before the first request lands.
	if env.Status.RestoredAt != nil && now.Sub(env.Status.RestoredAt.Time) < v1alpha1.GracePeriod {
		return
	}

	// A never-visited environment has no LastActivityAt; falling back to ActiveSince
	// stops it holding a slot until its TTL.
	lastSeen := env.Status.ActiveSince
	if env.Status.LastActivityAt != nil {
		lastSeen = env.Status.LastActivityAt
	}
	if lastSeen == nil {
		return
	}

	idle := now.Sub(lastSeen.Time)
	warmAfter, deepAfter := HibernationThresholds(env.Spec.Lifecycle)
	switch {
	case deepAfter > 0 && idle > deepAfter:
		m.patchState(ctx, env, v1alpha1.StateDeepHibernated, "idle beyond deep-hibernate threshold")
	case warmAfter > 0 && idle > warmAfter:
		m.patchState(ctx, env, v1alpha1.StateWarmHibernated, "idle beyond warm-hibernate threshold")
	}
}

// maybeDeepen moves a WARM_HIBERNATED environment to DEEP_HIBERNATED when it has
// been idle longer than the deep threshold. Idle time runs from the last real
// activity, which a restore resets, so a freshly woken environment is not
// immediately pushed back down.
func (m *Manager) maybeDeepen(ctx context.Context, env *v1alpha1.Environment, now time.Time) {
	if env.Spec.Lifecycle.Priority == v1alpha1.PriorityPinned {
		return
	}
	lastSeen := env.Status.ActiveSince
	if env.Status.LastActivityAt != nil {
		lastSeen = env.Status.LastActivityAt
	}
	if lastSeen == nil {
		return
	}
	_, deepAfter := HibernationThresholds(env.Spec.Lifecycle)
	if deepAfter > 0 && now.Sub(lastSeen.Time) > deepAfter {
		m.patchState(ctx, env, v1alpha1.StateDeepHibernated, "idle beyond deep-hibernate threshold")
	}
}

// HibernationThresholds returns the warm and deep thresholds. A non-normal priority
// overrides the explicit spec fields. A zero result means "no threshold".
func HibernationThresholds(lp v1alpha1.LifecyclePolicy) (warm, deep time.Duration) {
	switch lp.Priority {
	case v1alpha1.PriorityHigh:
		return 30 * time.Minute, 4 * time.Hour
	case v1alpha1.PriorityLow:
		return 5 * time.Minute, 30 * time.Minute
	default:
		return util.ParseDuration(lp.WarmHibernateAfter), util.ParseDuration(lp.DeepHibernateAfter)
	}
}

func (m *Manager) clearPredictiveTrigger(ctx context.Context, env *v1alpha1.Environment) {
	patch := client.MergeFrom(env.DeepCopy())
	env.Status.RestorationTrigger = v1alpha1.TriggerReactive
	if err := m.client.Status().Patch(ctx, env, patch); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "clear predictive trigger", "environment", env.Name)
	}
}

// patchState sends only the diff (not the whole status), so it cannot clobber fields
// the operator wrote between the List and the Patch.
func (m *Manager) patchState(ctx context.Context, env *v1alpha1.Environment, state v1alpha1.LifecycleState, msg string) {
	patch := client.MergeFrom(env.DeepCopy())
	env.Status.LifecycleState = state
	env.Status.Message = msg
	if err := m.client.Status().Patch(ctx, env, patch); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "patch lifecycle state", "environment", env.Name, "state", state)
	}
}
