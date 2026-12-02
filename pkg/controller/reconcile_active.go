package controller

import (
	"context"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
)

// reconcileActive is the steady state. It does two things:
//
//  1. Rolls out a changed spec. A new commit arrives as `synchronize`, which patches
//     Spec.Image.Tag and bumps Generation. Without this branch the new image would
//     never be deployed.
//  2. Clears the hibernation inventory, so replica counts captured at the last
//     hibernation cannot go stale if the user rescales their own Deployment.
func (r *EnvironmentReconciler) reconcileActive(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	ns := env.Status.NamespaceName

	if env.Status.ObservedGeneration != env.Generation {
		return r.rollout(ctx, env, ns)
	}

	if len(env.Status.HibernatedWorkloads) > 0 {
		patch := client.MergeFrom(env.DeepCopy())
		env.Status.HibernatedWorkloads = nil
		if err := r.Status().Patch(ctx, env, patch); err != nil {
			return ctrl.Result{}, fmt.Errorf("clear hibernation inventory: %w", err)
		}
	}

	// Capture the digest if provisioning finished before any Pod reported one.
	if env.Status.ImageDigest == "" {
		if digest, err := r.Provisioner.ResolveImageDigest(ctx, ns, env.Name); err == nil && digest != "" {
			patch := client.MergeFrom(env.DeepCopy())
			env.Status.ImageDigest = digest
			if err := r.Status().Patch(ctx, env, patch); err != nil {
				return ctrl.Result{}, fmt.Errorf("record image digest: %w", err)
			}
		}
	}

	// No periodic requeue: hibernation is driven by the lifecycle manager's tick.
	return ctrl.Result{}, nil
}

// rollout applies a changed spec to a running environment as a rolling update.
func (r *EnvironmentReconciler) rollout(ctx context.Context, env *v1alpha1.Environment, ns string) (ctrl.Result, error) {
	// The stored digest pins the OLD image; a new tag must not be shadowed by it.
	if env.Status.ImageDigest != "" {
		env.Status.ImageDigest = ""
		if err := r.Status().Update(ctx, env); err != nil {
			return ctrl.Result{}, fmt.Errorf("clear stale image digest: %w", err)
		}
	}
	if err := r.Provisioner.EnsureResourceQuota(ctx, env, ns); err != nil {
		return r.provisioningError(ctx, env, err)
	}
	if err := r.Provisioner.EnsureDeployment(ctx, env, ns, 1); err != nil {
		return r.provisioningError(ctx, env, err)
	}
	if err := r.Provisioner.EnsureService(ctx, env, ns); err != nil {
		return ctrl.Result{}, err
	}
	ready, err := r.Provisioner.IsDeploymentReady(ctx, ns, env.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: readinessRequeue}, nil
	}
	if digest, err := r.Provisioner.ResolveImageDigest(ctx, ns, env.Name); err == nil && digest != "" {
		env.Status.ImageDigest = digest
	}
	// Writing ObservedGeneration marks the rollout as done.
	env.Status.ObservedGeneration = 0
	return ctrl.Result{}, r.setStatus(ctx, env, v1alpha1.StateActive, "rolled out new spec")
}
