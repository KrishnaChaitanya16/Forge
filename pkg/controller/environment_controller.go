// Package controller implements the Environment reconciler.
package controller

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/capacity"
	"github.com/KrishnaChaitanya16/Forge/pkg/metrics"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
)

// EnvironmentReconciler drives Environments through their lifecycle. All state
// lives in the CRD status, so an operator restart loses nothing.
type EnvironmentReconciler struct {
	client.Client
	Recorder record.EventRecorder

	// Domain is the preview-URL suffix (FORGE_DOMAIN). It must equal the gateway's
	// configured domain or every preview URL 404s.
	Domain string

	Provisioner    *provisioner.Provisioner
	CapacityWorker capacity.Admitter
}

// Reconcile dispatches by lifecycle state.
func (r *EnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	if apierrors.IsConflict(err) {
		// Someone else wrote the object; retry with a fresh copy.
		return ctrl.Result{Requeue: true}, nil
	}
	return res, err
}

func (r *EnvironmentReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := ctrl.LoggerFrom(ctx).WithValues("environment", req.Name)
	ctx = ctrl.LoggerInto(ctx, log)

	env := &v1alpha1.Environment{}
	if err := r.Get(ctx, req.NamespacedName, env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !env.DeletionTimestamp.IsZero() {
		return r.reconcileTerminating(ctx, env)
	}

	if !controllerutil.ContainsFinalizer(env, v1alpha1.ForgeFinalizer) {
		controllerutil.AddFinalizer(env, v1alpha1.ForgeFinalizer)
		return ctrl.Result{}, r.Update(ctx, env)
	}

	switch env.Status.LifecycleState {
	case "", v1alpha1.StateProvisioning:
		return r.reconcileProvisioning(ctx, env)
	case v1alpha1.StateActive:
		return r.reconcileActive(ctx, env)
	case v1alpha1.StateWarmHibernated:
		return r.reconcileWarmHibernated(ctx, env)
	case v1alpha1.StateDeepHibernated:
		return r.reconcileDeepHibernated(ctx, env)
	case v1alpha1.StateRestoring:
		return r.reconcileRestoring(ctx, env)
	case v1alpha1.StateRestorationFailed:
		return r.reconcileRestorationFailed(ctx, env)
	case v1alpha1.StateTerminating:
		return r.reconcileTerminating(ctx, env)
	case v1alpha1.StateProvisioningFailed:
		return r.reconcileProvisioningFailed(ctx, env)
	case v1alpha1.StateTerminated:
		return ctrl.Result{}, nil
	default:
		log.Info("unhandled state", "state", env.Status.LifecycleState)
		return ctrl.Result{}, nil
	}
}

// SetupWithManager registers watches.
func (r *EnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.Environment{}).
		// Reconcile when the owned Namespace changes (e.g. deleted externally).
		Owns(&corev1.Namespace{}).
		Complete(r)
}

// setStatus moves the environment to state/msg.
//
// The equality guard is load-bearing: handlers call it with an unchanged state on
// every requeue, and an unguarded write fires a watch event that re-reconciles —
// a tight loop that pins a core.
func (r *EnvironmentReconciler) setStatus(ctx context.Context, env *v1alpha1.Environment,
	state v1alpha1.LifecycleState, msg string) error {

	if env.Status.LifecycleState == state &&
		env.Status.Message == msg &&
		env.Status.ObservedGeneration == env.Generation {
		return nil
	}
	env.Status.LifecycleState = state
	env.Status.Message = msg
	env.Status.ObservedGeneration = env.Generation
	if err := r.Status().Update(ctx, env); err != nil {
		return fmt.Errorf("update status to %s: %w", state, err)
	}
	return nil
}

// setStatusMessageOnly updates only the message (e.g. which workload blocks a restore).
func (r *EnvironmentReconciler) setStatusMessageOnly(ctx context.Context, env *v1alpha1.Environment, msg string) error {
	if env.Status.Message == msg {
		return nil
	}
	env.Status.Message = msg
	if err := r.Status().Update(ctx, env); err != nil {
		return fmt.Errorf("update status message: %w", err)
	}
	return nil
}

// setFailure records the cause alongside a failure state and emits the matching
// counter — here and only here, so a requeue re-entering the state cannot double-count.
func (r *EnvironmentReconciler) setFailure(ctx context.Context, env *v1alpha1.Environment,
	state v1alpha1.LifecycleState, cause error) error {

	if env.Status.LifecycleState == state {
		return nil
	}
	env.Status.LastFailureReason = cause.Error()
	switch state {
	case v1alpha1.StateProvisioningFailed:
		metrics.RecordProvisioningFailure(classifyFailure(cause))
	case v1alpha1.StateRestorationFailed:
		metrics.RecordRestorationFailure(classifyFailure(cause))
	}
	ctrl.LoggerFrom(ctx).Error(cause, "environment failed", "state", state)
	return r.setStatus(ctx, env, state, cause.Error())
}

// classifyFailure maps an error to a bounded metric label (timeout|image_pull|quota|other).
func classifyFailure(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timed out"):
		return "timeout"
	case strings.Contains(msg, "imagepull") || strings.Contains(msg, "image pull"):
		return "image_pull"
	case strings.Contains(msg, "quota"):
		return "quota"
	default:
		return "other"
	}
}
