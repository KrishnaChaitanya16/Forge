package controller

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
)

// scaleConcurrency caps parallel API calls so a 20-workload namespace does not open
// 20 simultaneous connections.
const scaleConcurrency = 8

const deepHibernatedMessage = "forge-owned workloads removed; metadata and inventory retained"

func warmHibernatedMessage(n int) string { return fmt.Sprintf("%d workloads scaled to zero", n) }

// takeInventory records the workloads to hibernate — exactly once. Re-inventorying
// a half-scaled namespace would record OriginalReplicas: 0 and the environment
// would restore to zero replicas permanently. Returns blocked=true when the
// namespace has too many workloads to hibernate.
func (r *EnvironmentReconciler) takeInventory(ctx context.Context, env *v1alpha1.Environment, ns string) (blocked bool, err error) {
	if len(env.Status.HibernatedWorkloads) > 0 {
		return false, nil
	}
	inv, unmanaged, err := r.Provisioner.InventoryWorkloads(ctx, ns)
	if err != nil {
		return false, err
	}
	if len(inv) > v1alpha1.MaxHibernatedWorkloads {
		return true, nil
	}
	env.Status.HibernationBlocked = false
	env.Status.HibernatedWorkloads = inv
	env.Status.UnmanagedWorkloads = unmanaged
	if err := r.Status().Update(ctx, env); err != nil {
		return false, fmt.Errorf("persist hibernation inventory: %w", err) // conflict → requeue
	}
	return false, nil
}

// blockHibernation reverts to ACTIVE with a sticky flag. Reverting alone would flap:
// the lifecycle manager would re-request hibernation on every tick forever.
func (r *EnvironmentReconciler) blockHibernation(ctx context.Context, env *v1alpha1.Environment, ns string) (ctrl.Result, error) {
	inv, _, err := r.Provisioner.InventoryWorkloads(ctx, ns)
	if err != nil {
		return ctrl.Result{}, err
	}
	env.Status.HibernationBlocked = true
	return ctrl.Result{}, r.setStatus(ctx, env, v1alpha1.StateActive,
		fmt.Sprintf("hibernation blocked: %d workloads exceeds limit of %d", len(inv), v1alpha1.MaxHibernatedWorkloads))
}

// noteSpecChange drops the pinned image digest if the spec changed while the
// environment was asleep, so the restore pulls the new tag instead of the old image.
// The caller's final setStatus persists the change.
func noteSpecChange(env *v1alpha1.Environment) {
	if env.Status.ObservedGeneration != 0 && env.Status.ObservedGeneration != env.Generation {
		env.Status.ImageDigest = ""
	}
}

func (r *EnvironmentReconciler) reconcileWarmHibernated(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	ns := env.Status.NamespaceName

	blocked, err := r.takeInventory(ctx, env, ns)
	if err != nil {
		return ctrl.Result{}, err
	}
	if blocked {
		return r.blockHibernation(ctx, env, ns)
	}

	// HPAs go first: scaling first lets the HPA see replicas=0 and scale back up.
	if err := r.Provisioner.CaptureAndDeleteHPAs(ctx, ns, env.Status.HibernatedWorkloads, r.persistStatus(env)); err != nil {
		return ctrl.Result{}, err
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(scaleConcurrency)
	for i := range env.Status.HibernatedWorkloads {
		w := env.Status.HibernatedWorkloads[i]
		g.Go(func() error { return r.Provisioner.ScaleWorkload(gctx, ns, w, 0) })
	}
	if err := g.Wait(); err != nil {
		return ctrl.Result{}, err // idempotent: the next reconcile re-scales the rest
	}

	noteSpecChange(env)
	msg := warmHibernatedMessage(len(env.Status.HibernatedWorkloads))
	if env.Status.Message != msg { // first completion only; keeps metrics and Release single-shot
		metrics.RecordHibernation("warm")
		// The slot is freed here: this is the first moment capacity is genuinely free.
		r.CapacityWorker.Release(env.Name)
	}
	// setStatus writes the whole status, persisting the HPA specs captured above.
	return ctrl.Result{}, r.forceStatus(ctx, env, v1alpha1.StateWarmHibernated, msg)
}

func (r *EnvironmentReconciler) reconcileDeepHibernated(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	ns := env.Status.NamespaceName

	// Deep hibernation can be entered straight from ACTIVE (capacity eviction), so
	// the inventory may not exist yet.
	blocked, err := r.takeInventory(ctx, env, ns)
	if err != nil {
		return ctrl.Result{}, err
	}
	if blocked {
		return r.blockHibernation(ctx, env, ns)
	}
	if err := r.Provisioner.CaptureAndDeleteHPAs(ctx, ns, env.Status.HibernatedWorkloads, r.persistStatus(env)); err != nil {
		return ctrl.Result{}, err
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(scaleConcurrency)
	for i := range env.Status.HibernatedWorkloads {
		w := env.Status.HibernatedWorkloads[i]
		g.Go(func() error {
			if w.ForgeOwned {
				// Only Forge-created workloads are deleted: they are rebuilt from spec.
				return r.Provisioner.DeleteWorkload(gctx, ns, w)
			}
			// A user-created Deployment has no stored spec; scale, never delete.
			return r.Provisioner.ScaleWorkload(gctx, ns, w, 0)
		})
	}
	// The Ingress is deliberately kept so the hostname still reaches the gateway.
	g.Go(func() error { return r.Provisioner.DeleteService(gctx, env, ns) })
	if err := g.Wait(); err != nil {
		return ctrl.Result{}, err
	}

	noteSpecChange(env)
	if env.Status.Message != deepHibernatedMessage {
		metrics.RecordHibernation("deep")
		r.CapacityWorker.Release(env.Name)
	}
	return ctrl.Result{}, r.forceStatus(ctx, env, v1alpha1.StateDeepHibernated, deepHibernatedMessage)
}

// forceStatus is setStatus that also persists in-memory status mutations (captured
// HPA specs, cleared digest) even when state and message are unchanged.
func (r *EnvironmentReconciler) forceStatus(ctx context.Context, env *v1alpha1.Environment,
	state v1alpha1.LifecycleState, msg string) error {

	env.Status.LifecycleState = state
	env.Status.Message = msg
	env.Status.ObservedGeneration = env.Generation
	if err := r.Status().Update(ctx, env); err != nil {
		return fmt.Errorf("update status to %s: %w", state, err)
	}
	return nil
}

// persistStatus returns a callback that writes the current in-memory status.
func (r *EnvironmentReconciler) persistStatus(env *v1alpha1.Environment) func(context.Context) error {
	return func(ctx context.Context) error { return r.Status().Update(ctx, env) }
}
