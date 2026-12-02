package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
)

const (
	restorationTimeout     = 60 * time.Second
	maxRestorationAttempts = 3
	restoreRequeue         = 2 * time.Second

	// conditionRestoreSource records whether a restore started from warm or deep
	// hibernation. By the time RESTORING runs the lifecycle state no longer says.
	conditionRestoreSource = "RestoreSource"
	// conditionRestorationFailed's transition time anchors the retry backoff.
	conditionRestorationFailed = "RestorationFailed"
)

func (r *EnvironmentReconciler) reconcileRestoring(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	ns := env.Status.NamespaceName

	// First entry: stamp the start time and remember where we restore from.
	if env.Status.RestorationStartedAt == nil {
		from := "warm"
		if exists, err := r.Provisioner.DeploymentExists(ctx, ns, env.Name); err != nil {
			return ctrl.Result{}, err
		} else if !exists {
			from = "deep"
		}
		now := metav1.Now()
		env.Status.RestorationStartedAt = &now
		meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type: conditionRestoreSource, Status: metav1.ConditionTrue, Reason: from, Message: "restoring from " + from,
		})
		if err := r.Status().Update(ctx, env); err != nil {
			return ctrl.Result{}, fmt.Errorf("stamp restoration start: %w", err)
		}
	}
	from := restoreSource(env)

	// A spec change while asleep — or mid-restore, e.g. a new commit — must not be
	// shadowed by the old pinned digest. Cleared in memory on every pass and
	// persisted with the final status write, so the new commit is applied as part of
	// this restore rather than lost.
	noteSpecChange(env)

	// Timeout is measured from RestorationStartedAt, never RestoredAt (nil until success).
	if time.Since(env.Status.RestorationStartedAt.Time) > restorationTimeout {
		metrics.RecordRestoration(from, "timeout", time.Since(env.Status.RestorationStartedAt.Time))
		env.Status.RestorationAttempts++
		return ctrl.Result{}, r.failRestoration(ctx, env, errors.New("readiness probe did not pass within 60s"))
	}

	workloads := env.Status.HibernatedWorkloads
	if len(workloads) == 0 {
		// Nothing was inventoried; the primary Deployment always exists for Forge.
		workloads = []v1alpha1.HibernatedWorkload{{
			Kind: provisioner.KindDeployment, Name: env.Name, OriginalReplicas: 1, ForgeOwned: true,
		}}
	}

	// Restore every workload to its ORIGINAL replica count, in parallel.
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(scaleConcurrency)
	for i := range workloads {
		w := workloads[i]
		g.Go(func() error {
			if w.ForgeOwned {
				// Create-or-update: correct whether deleted (deep) or scaled to zero (warm).
				return r.Provisioner.EnsureWorkload(gctx, env, ns, w, w.OriginalReplicas)
			}
			return r.Provisioner.ScaleWorkload(gctx, ns, w, w.OriginalReplicas)
		})
	}
	g.Go(func() error { return r.Provisioner.EnsureService(gctx, env, ns) })
	if err := g.Wait(); err != nil {
		return ctrl.Result{}, err
	}

	// HPAs only after the workloads exist, or the HPA controller backs off.
	if err := r.Provisioner.RestoreHPAs(ctx, ns, workloads); err != nil {
		return ctrl.Result{}, err
	}

	ready, notReady, err := r.Provisioner.AreWorkloadsReady(ctx, ns, workloads)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: restoreRequeue},
			r.setStatusMessageOnly(ctx, env, "waiting for "+strings.Join(notReady, ", "))
	}

	// Capture the digest of what is now running (cleared above after a spec change).
	if env.Status.ImageDigest == "" {
		if digest, err := r.Provisioner.ResolveImageDigest(ctx, ns, env.Name); err == nil && digest != "" {
			env.Status.ImageDigest = digest
		}
	}

	// Duration is measured BEFORE assigning RestoredAt.
	duration := time.Since(env.Status.RestorationStartedAt.Time)
	now := metav1.Now()
	env.Status.RestoredAt = &now
	env.Status.LastActivityAt = &now // prevents immediate re-hibernation
	env.Status.RestorationAttempts = 0
	env.Status.LastFailureReason = ""
	env.Status.RestorationStartedAt = nil
	meta.RemoveStatusCondition(&env.Status.Conditions, conditionRestoreSource)
	// The inventory is NOT cleared here: reconcileActive clears it once ACTIVE is
	// confirmed, so a requeue mid-restore still has the original replica counts.

	// from ∈ {warm, deep} — never the environment name (cardinality).
	metrics.RecordRestoration(from, "success", duration)
	return ctrl.Result{}, r.setStatus(ctx, env, v1alpha1.StateActive, "restored "+from)
}

func restoreSource(env *v1alpha1.Environment) string {
	if c := meta.FindStatusCondition(env.Status.Conditions, conditionRestoreSource); c != nil && c.Reason == "deep" {
		return "deep"
	}
	return "warm"
}

// failRestoration moves to RESTORATION_FAILED, keeping the attempt counter.
func (r *EnvironmentReconciler) failRestoration(ctx context.Context, env *v1alpha1.Environment, cause error) error {
	env.Status.LastFailureReason = cause.Error()
	env.Status.RestorationStartedAt = nil
	metrics.RecordRestorationFailure(classifyFailure(cause))
	meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type: conditionRestorationFailed, Status: metav1.ConditionTrue, Reason: "Timeout", Message: cause.Error(),
	})
	return r.forceStatus(ctx, env, v1alpha1.StateRestorationFailed,
		fmt.Sprintf("timed out (attempt %d)", env.Status.RestorationAttempts))
}

// reconcileRestorationFailed retries with exponential backoff (30s, 60s, 120s), and
// holds after maxRestorationAttempts until a real request resets it.
func (r *EnvironmentReconciler) reconcileRestorationFailed(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	if env.Status.RestorationAttempts >= maxRestorationAttempts {
		return ctrl.Result{}, nil
	}
	return r.retryRestoration(ctx, env)
}

func (r *EnvironmentReconciler) retryRestoration(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	// 2^(n-1) × 30s. A naive n*n*30s gives 30s/120s/270s instead of 30/60/120.
	attempts := env.Status.RestorationAttempts
	if attempts < 1 {
		attempts = 1
	}
	backoff := time.Duration(1<<uint(attempts-1)) * 30 * time.Second

	// The backoff is measured from the moment the failure was recorded.
	if c := meta.FindStatusCondition(env.Status.Conditions, conditionRestorationFailed); c != nil {
		if wait := backoff - time.Since(c.LastTransitionTime.Time); wait > 0 {
			return ctrl.Result{RequeueAfter: wait}, nil
		}
	}
	meta.RemoveStatusCondition(&env.Status.Conditions, conditionRestorationFailed)
	return ctrl.Result{}, r.forceStatus(ctx, env, v1alpha1.StateRestoring,
		fmt.Sprintf("retrying restoration (attempt %d/%d)", env.Status.RestorationAttempts+1, maxRestorationAttempts))
}
