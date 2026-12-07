package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
	"github.com/KrishnaChaitanya16/Forge/pkg/util"
	"golang.org/x/sync/errgroup"
)

const (
	provisioningTimeout = 10 * time.Minute
	capacityRequeue     = 30 * time.Second
	readinessRequeue    = 5 * time.Second
	waitingForCapacity  = "waiting for capacity slot"
)

// reconcileProvisioning creates everything an environment needs, idempotently.
func (r *EnvironmentReconciler) reconcileProvisioning(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	// Stamp start time, TTL expiry and preview URL on first entry. ExpiresAt is
	// computed at acceptance, not readiness, and never extended afterwards.
	if env.Status.ProvisioningStartedAt == nil {
		now := metav1.Now()
		env.Status.ProvisioningStartedAt = &now
		if env.Status.ExpiresAt == nil {
			expiresAt := metav1.NewTime(now.Add(util.ParseDuration(env.Spec.Lifecycle.TTL)))
			env.Status.ExpiresAt = &expiresAt
		}
		// Exactly env.Name + domain: the gateway strips the domain suffix and looks
		// the remainder up verbatim as the CRD name.
		env.Status.PreviewURL = fmt.Sprintf("%s.%s", env.Name, r.Domain)
		if env.Status.LifecycleState == "" {
			env.Status.LifecycleState = v1alpha1.StateProvisioning
		}
		if err := r.Status().Update(ctx, env); err != nil {
			return ctrl.Result{}, fmt.Errorf("stamp provisioning start: %w", err)
		}
	}

	if time.Since(env.Status.ProvisioningStartedAt.Time) > provisioningTimeout {
		metrics.RecordProvisioningDuration("timeout", time.Since(env.Status.ProvisioningStartedAt.Time))
		return ctrl.Result{}, r.setFailure(ctx, env, v1alpha1.StateProvisioningFailed,
			errors.New("provisioning timed out after 10 minutes"))
	}

	// 1. Capacity. Asked once, before the namespace exists: after that the
	// environment holds resources and is counted as active, so asking again would
	// risk refusing one that is already mid-provisioning.
	if env.Status.NamespaceName == "" {
		if err := r.CapacityWorker.Admit(ctx, env.Name, env.Spec.Lifecycle.Priority); err != nil {
			return ctrl.Result{RequeueAfter: capacityRequeue},
				r.setStatus(ctx, env, v1alpha1.StateProvisioning, waitingForCapacity)
		}
	}

	// 2. Namespace; persist its name immediately.
	ns, err := r.Provisioner.EnsureNamespace(ctx, env)
	if err != nil {
		return ctrl.Result{}, err
	}
	if env.Status.NamespaceName != ns.Name {
		env.Status.NamespaceName = ns.Name
		if err := r.Status().Update(ctx, env); err != nil {
			return ctrl.Result{}, fmt.Errorf("persist namespace name: %w", err)
		}
	}

	// 3. Quota, LimitRange, NetworkPolicies.
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	g.Go(func() error { return r.Provisioner.EnsureResourceQuota(gctx, env, ns.Name) })
	g.Go(func() error { return r.Provisioner.EnsureNetworkPolicies(gctx, env, ns.Name) })
	if err := g.Wait(); err != nil {
		return r.provisioningError(ctx, env, err)
	}

	// 4-6. Deployment, Service, Ingress.
	if err := r.Provisioner.EnsureDeployment(ctx, env, ns.Name, 1); err != nil {
		return r.provisioningError(ctx, env, err)
	}
	if err := r.Provisioner.EnsureService(ctx, env, ns.Name); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.Provisioner.EnsureIngress(ctx, env, ns.Name); err != nil {
		return ctrl.Result{}, err
	}

	// 7. Readiness.
	ready, err := r.Provisioner.IsDeploymentReady(ctx, ns.Name, env.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: readinessRequeue},
			r.setStatus(ctx, env, v1alpha1.StateProvisioning, "waiting for deployment to become ready")
	}

	// 8. Capture the digest of the running image for future restorations.
	if digest, err := r.Provisioner.ResolveImageDigest(ctx, ns.Name, env.Name); err == nil && digest != "" {
		env.Status.ImageDigest = digest
	}

	now := metav1.Now()
	env.Status.ActiveSince = &now
	// Seeded so a never-visited environment still hibernates after the idle window
	// instead of holding a slot until its TTL.
	env.Status.LastActivityAt = &now

	// Counted once, on the transition into ACTIVE.
	if env.Status.LifecycleState != v1alpha1.StateActive {
		metrics.RecordProvisioningDuration("success", time.Since(env.Status.ProvisioningStartedAt.Time))
	}
	return ctrl.Result{}, r.setStatus(ctx, env, v1alpha1.StateActive, "environment ready")
}

// provisioningError fails the environment for a spec that can never work and
// retries (with backoff) anything else; the 10-minute timeout bounds the retries.
func (r *EnvironmentReconciler) provisioningError(ctx context.Context, env *v1alpha1.Environment, err error) (ctrl.Result, error) {
	if errors.Is(err, provisioner.ErrInvalidSpec) {
		return ctrl.Result{}, r.setFailure(ctx, env, v1alpha1.StateProvisioningFailed, err)
	}
	return ctrl.Result{}, err
}

// reconcileProvisioningFailed retries provisioning when the spec changes (a new
// commit), and otherwise holds.
func (r *EnvironmentReconciler) reconcileProvisioningFailed(ctx context.Context, env *v1alpha1.Environment) (ctrl.Result, error) {
	if env.Status.ObservedGeneration == env.Generation {
		return ctrl.Result{}, nil
	}
	env.Status.ProvisioningStartedAt = nil
	env.Status.LastFailureReason = ""
	env.Status.ImageDigest = ""
	return ctrl.Result{Requeue: true}, r.setStatus(ctx, env, v1alpha1.StateProvisioning, "retrying after spec change")
}
