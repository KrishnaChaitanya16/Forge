package controller

import (
	"context"
	"fmt"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
)

const (
	terminationRequeue   = 5 * time.Second
	terminationStuckWait = 5 * time.Minute
)

// reconcileTerminating deletes the namespace, waits for it to be gone, then
// releases the finalizer. Namespace deletion is asynchronous.
func (r *EnvironmentReconciler) reconcileTerminating(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	// TTL expiry and PR-close arrive as a state change, not a delete. Delete the
	// Environment itself so the finalizer path below runs to completion.
	if env.DeletionTimestamp.IsZero() {
		if err := client.IgnoreNotFound(r.Delete(ctx, env)); err != nil {
			return ctrl.Result{}, fmt.Errorf("delete environment %s: %w", env.Name, err)
		}
		return ctrl.Result{Requeue: true}, nil
	}

	if env.Status.LifecycleState != v1alpha1.StateTerminating {
		msg := "terminating"
		if m := env.Status.Message; m == "PR closed" || m == "TTL expired" {
			msg = m // keeps the termination reason recoverable for metrics
		}
		if err := r.setStatus(ctx, env, v1alpha1.StateTerminating, msg); err != nil {
			return ctrl.Result{}, err
		}
	}

	ns := env.Status.NamespaceName
	if ns != "" {
		exists, err := r.Provisioner.NamespaceExists(ctx, ns)
		if err != nil {
			return ctrl.Result{}, err
		}
		if exists {
			if err := client.IgnoreNotFound(r.Provisioner.DeleteNamespace(ctx, ns)); err != nil {
				return ctrl.Result{}, err
			}
			// A finalizer on a resource inside the namespace can block deletion
			// forever; surface it rather than requeueing silently.
			if time.Since(env.DeletionTimestamp.Time) > terminationStuckWait {
				return ctrl.Result{RequeueAfter: 30 * time.Second}, r.setStatusMessageOnly(ctx, env,
					"namespace "+ns+" stuck terminating for >5m; check for finalizers on resources inside it")
			}
			return ctrl.Result{RequeueAfter: terminationRequeue}, nil
		}
	}

	// Counted and the slot freed once, when the namespace is confirmed gone — not
	// at request time, which would over-report on every requeue.
	metrics.RecordTermination(terminationReason(env))
	r.CapacityWorker.Release(env.Name)

	controllerutil.RemoveFinalizer(env, v1alpha1.ForgeFinalizer)
	if err := r.Update(ctx, env); err != nil {
		return ctrl.Result{}, fmt.Errorf("remove finalizer: %w", err)
	}
	return ctrl.Result{}, nil
}

// terminationReason maps to the bounded label set (ttl|pr_closed|manual). It reads
// ExpiresAt so no extra status field is needed.
func terminationReason(env *v1alpha1.Environment) string {
	if env.Status.ExpiresAt != nil && time.Now().After(env.Status.ExpiresAt.Time) {
		return "ttl"
	}
	if env.Status.Message == "PR closed" {
		return "pr_closed"
	}
	return "manual"
}
