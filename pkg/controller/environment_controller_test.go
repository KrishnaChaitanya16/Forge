package controller

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
)

func TestReconciler_Provisioning_CreatesAllResourcesAndBecomesActive(t *testing.T) {
	f := newFixture(t)

	f.reconcile() // adds finalizer
	res := f.reconcile()
	if res.RequeueAfter == 0 {
		t.Fatalf("expected a readiness requeue while the Deployment is not ready")
	}
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateProvisioning {
		t.Fatalf("state = %s, want PROVISIONING", got)
	}

	for _, check := range []struct {
		kind client.Object
		name string
	}{
		{&appsv1.Deployment{}, f.name},
		{&corev1.Service{}, f.name},
		{&networkingv1.Ingress{}, f.name},
		{&corev1.ResourceQuota{}, "forge-quota"},
		{&corev1.LimitRange{}, "forge-limits"},
		{&networkingv1.NetworkPolicy{}, "default-deny"},
		{&networkingv1.NetworkPolicy{}, "allow-gateway-ingress"},
		{&networkingv1.NetworkPolicy{}, "allow-dns-egress"},
	} {
		if !f.exists(check.kind, check.name) {
			t.Errorf("%T %q was not created", check.kind, check.name)
		}
	}
	ing := &networkingv1.Ingress{}
	f.exists(ing, f.name)
	if p := ing.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Port.Number; p != provisioner.GatewayServicePort {
		t.Errorf("Ingress backend port = %d, want the gateway Service port %d", p, provisioner.GatewayServicePort)
	}
	if d := f.deployment(f.name); d.Labels[v1alpha1.ForgeOwnedLabel] != "true" {
		t.Errorf("Deployment is missing the %s label; deep hibernation would skip it", v1alpha1.ForgeOwnedLabel)
	}

	f.markReady(f.name)
	f.reconcile()
	env := f.env()
	if env.Status.LifecycleState != v1alpha1.StateActive {
		t.Fatalf("state = %s, want ACTIVE", env.Status.LifecycleState)
	}
	if want := f.name + ".dev.local"; env.Status.PreviewURL != want {
		t.Errorf("previewURL = %q, want %q (gateway looks up the remainder verbatim)", env.Status.PreviewURL, want)
	}
	if env.Status.NamespaceName != f.ns || env.Status.ExpiresAt == nil || env.Status.LastActivityAt == nil {
		t.Errorf("status not fully populated: %+v", env.Status)
	}
}

func TestReconciler_Provisioning_AsksForCapacityOnlyOnce(t *testing.T) {
	f := newFixture(t)
	f.reconcile() // finalizer
	f.reconcile() // admitted, creates the namespace, waits for readiness
	f.reconcile() // requeue while still provisioning
	f.reconcile()
	if got := f.admitter.admits.Load(); got != 1 {
		t.Fatalf("Admit called %d times; an environment that already holds a namespace "+
			"must not be re-admitted, or it can be refused mid-provisioning", got)
	}
}

func TestReconciler_Provisioning_DuplicateReconcileIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	before := f.env()

	for i := 0; i < 3; i++ {
		f.reconcile()
	}
	after := f.env()
	if after.ResourceVersion != before.ResourceVersion {
		t.Errorf("repeated reconciles of an ACTIVE environment wrote to it (resourceVersion %s -> %s)",
			before.ResourceVersion, after.ResourceVersion)
	}
	if !before.Status.ExpiresAt.Equal(after.Status.ExpiresAt) {
		t.Errorf("expiresAt moved: %v -> %v", before.Status.ExpiresAt, after.Status.ExpiresAt)
	}
}

func TestReconciler_Provisioning_TimesOutToProvisioningFailed(t *testing.T) {
	f := newFixture(t)
	f.reconcile()
	f.reconcile()

	env := f.env()
	old := metav1.NewTime(time.Now().Add(-11 * time.Minute))
	env.Status.ProvisioningStartedAt = &old
	if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	f.reconcile()
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateProvisioningFailed {
		t.Fatalf("state = %s, want PROVISIONING_FAILED", got)
	}
}

func TestReconciler_Provisioning_InvalidResourcesFailsWithoutRetry(t *testing.T) {
	f := newFixture(t)
	env := f.env()
	env.Spec.Resources = v1alpha1.ResourceSpec{CPURequest: "900m", CPULimit: "100m"}
	if err := testEnv.Client.Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	f.reconcile()
	f.reconcile()
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateProvisioningFailed {
		t.Fatalf("state = %s, want PROVISIONING_FAILED for requests > limits", got)
	}
}

func TestReconciler_WarmHibernation_ScalesAllWorkloadsToZero(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.addUserDeployment("worker", 3)
	f.addCronJob("nightly")

	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()

	for _, name := range []string{f.name, "worker"} {
		if r := *f.deployment(name).Spec.Replicas; r != 0 {
			t.Errorf("deployment %s replicas = %d, want 0", name, r)
		}
	}
	cj := &batchv1.CronJob{}
	f.exists(cj, "nightly")
	if cj.Spec.Suspend == nil || !*cj.Spec.Suspend {
		t.Errorf("cronjob not suspended")
	}

	env := f.env()
	if env.Status.LifecycleState != v1alpha1.StateWarmHibernated {
		t.Fatalf("state = %s", env.Status.LifecycleState)
	}
	got := map[string]int32{}
	for _, w := range env.Status.HibernatedWorkloads {
		got[w.Kind+"/"+w.Name] = w.OriginalReplicas
	}
	if got["Deployment/worker"] != 3 || got["Deployment/"+f.name] != 1 || got["CronJob/nightly"] != 1 {
		t.Errorf("inventory = %v", got)
	}
	if f.admitter.released.Load() == 0 {
		t.Errorf("capacity slot was not released on hibernation")
	}
}

func TestReconciler_WarmHibernation_DoesNotReinventoryHalfScaledNamespace(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.addUserDeployment("worker", 3)
	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()

	// A requeue after a partial failure re-enters the handler with workloads already at 0.
	f.reconcile()
	f.reconcile()
	for _, w := range f.env().Status.HibernatedWorkloads {
		if w.OriginalReplicas == 0 {
			t.Fatalf("%s recorded with originalReplicas 0; restore would leave it dead", w.Name)
		}
	}
}

func TestReconciler_WarmHibernation_BlocksWhenTooManyWorkloads(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	for i := 0; i < v1alpha1.MaxHibernatedWorkloads; i++ { // + the primary = 21
		f.addUserDeployment("w"+string(rune('a'+i)), 1)
	}
	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()

	env := f.env()
	if env.Status.LifecycleState != v1alpha1.StateActive || !env.Status.HibernationBlocked {
		t.Fatalf("state=%s blocked=%v, want ACTIVE with HibernationBlocked", env.Status.LifecycleState, env.Status.HibernationBlocked)
	}
	if r := *f.deployment(f.name).Spec.Replicas; r != 1 {
		t.Errorf("a blocked environment must not be scaled; replicas = %d", r)
	}
}

func TestReconciler_WarmHibernation_DeletesHPABeforeScaleAndRestoresAfterScaleUp(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.addUserDeployment("web", 3)
	f.addHPA("web-hpa", "web")

	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()

	if f.exists(&autoscalingv2.HorizontalPodAutoscaler{}, "web-hpa") {
		t.Fatalf("HPA still exists after hibernation; it would scale the Deployment back up")
	}
	var captured v1alpha1.HibernatedWorkload
	for _, w := range f.env().Status.HibernatedWorkloads {
		if w.Name == "web" {
			captured = w
		}
	}
	if captured.HPAName != "web-hpa" || captured.HPASpec == "" {
		t.Fatalf("HPA not captured into status: %+v", captured)
	}

	f.podsGone()
	f.setState(v1alpha1.StateRestoring)
	f.reconcile()
	if r := *f.deployment("web").Spec.Replicas; r != 3 {
		t.Errorf("web restored to %d replicas, want original 3", r)
	}
	h := &autoscalingv2.HorizontalPodAutoscaler{}
	if !f.exists(h, "web-hpa") {
		t.Fatalf("HPA not restored")
	}
	if *h.Spec.MinReplicas != 2 || h.Spec.MaxReplicas != 5 {
		t.Errorf("restored HPA spec differs: %+v", h.Spec)
	}
}

func TestReconciler_Restoring_RestoresOriginalReplicasAndBecomesActive(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.addUserDeployment("worker", 3)
	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()

	f.podsGone()
	f.setState(v1alpha1.StateRestoring)
	res := f.reconcile()
	if res.RequeueAfter != restoreRequeue {
		t.Fatalf("expected a %s requeue while workloads are not ready, got %+v", restoreRequeue, res)
	}
	if msg := f.env().Status.Message; msg == "" || f.env().Status.LifecycleState != v1alpha1.StateRestoring {
		t.Errorf("state/message = %s / %q", f.env().Status.LifecycleState, msg)
	}

	f.markReady(f.name)
	f.markReady("worker")
	f.reconcile()
	env := f.env()
	if env.Status.LifecycleState != v1alpha1.StateActive {
		t.Fatalf("state = %s, want ACTIVE", env.Status.LifecycleState)
	}
	if r := *f.deployment("worker").Spec.Replicas; r != 3 {
		t.Errorf("worker replicas = %d, want 3", r)
	}
	if env.Status.RestoredAt == nil || env.Status.RestorationStartedAt != nil || env.Status.RestorationAttempts != 0 {
		t.Errorf("restoration bookkeeping wrong: %+v", env.Status)
	}

	// reconcileActive clears the inventory so it cannot go stale.
	f.reconcile()
	if n := len(f.env().Status.HibernatedWorkloads); n != 0 {
		t.Errorf("inventory not cleared once ACTIVE: %d entries", n)
	}
}

func TestReconciler_DeepHibernation_DeletesForgeOwnedKeepsIngressAndRestores(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.addUserDeployment("worker", 2)
	f.setState(v1alpha1.StateDeepHibernated)
	f.reconcile()

	if f.exists(&appsv1.Deployment{}, f.name) {
		t.Errorf("Forge-owned Deployment should be deleted in deep hibernation")
	}
	if f.exists(&corev1.Service{}, f.name) {
		t.Errorf("Service should be deleted in deep hibernation")
	}
	if !f.exists(&networkingv1.Ingress{}, f.name) {
		t.Errorf("Ingress must survive deep hibernation or the environment can never be woken")
	}
	if r := *f.deployment("worker").Spec.Replicas; r != 0 {
		t.Errorf("user Deployment must be scaled to 0, not deleted; replicas = %d", r)
	}

	f.podsGone()
	f.setState(v1alpha1.StateRestoring)
	f.reconcile()
	if !f.exists(&appsv1.Deployment{}, f.name) || !f.exists(&corev1.Service{}, f.name) {
		t.Fatalf("restore did not recreate the deleted workloads")
	}
	f.markReady(f.name)
	f.markReady("worker")
	f.reconcile()
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateActive {
		t.Fatalf("state = %s, want ACTIVE", got)
	}
	if cond := meta.FindStatusCondition(f.env().Status.Conditions, conditionRestoreSource); cond != nil {
		t.Errorf("restore-source condition leaked after success: %+v", cond)
	}
}

func TestReconciler_Restoring_TimeoutSetsRestorationFailed(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()
	f.podsGone()
	f.setState(v1alpha1.StateRestoring)
	f.reconcile() // stamps RestorationStartedAt; Deployment never becomes ready

	env := f.env()
	old := metav1.NewTime(time.Now().Add(-61 * time.Second))
	env.Status.RestorationStartedAt = &old
	if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	f.reconcile()

	env = f.env()
	if env.Status.LifecycleState != v1alpha1.StateRestorationFailed {
		t.Fatalf("state = %s, want RESTORATION_FAILED (must not hang)", env.Status.LifecycleState)
	}
	if env.Status.RestorationAttempts != 1 {
		t.Errorf("attempts = %d, want 1", env.Status.RestorationAttempts)
	}
}

func TestReconciler_RestorationFailed_HoldsAfterMaxAttempts(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	env := f.env()
	env.Status.LifecycleState = v1alpha1.StateRestorationFailed
	env.Status.RestorationAttempts = maxRestorationAttempts
	if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}

	res := f.reconcile()
	if res.Requeue || res.RequeueAfter != 0 {
		t.Errorf("must not requeue once attempts are exhausted: %+v", res)
	}
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateRestorationFailed {
		t.Errorf("state = %s; must hold until a real request resets it", got)
	}
}

func TestReconciler_RestorationFailed_RetriesWithBackoff(t *testing.T) {
	tests := []struct {
		name     string
		attempts int
		wait     time.Duration
	}{
		{"first retry waits 30s", 1, 30 * time.Second},
		{"second retry waits 60s", 2, 60 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.provisionToActive()
			env := f.env()
			env.Status.LifecycleState = v1alpha1.StateRestorationFailed
			env.Status.RestorationAttempts = tt.attempts
			meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
				Type: conditionRestorationFailed, Status: metav1.ConditionTrue, Reason: "Timeout",
			})
			if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
				t.Fatal(err)
			}

			res := f.reconcile()
			if res.RequeueAfter <= tt.wait-5*time.Second || res.RequeueAfter > tt.wait {
				t.Errorf("RequeueAfter = %s, want ≈%s", res.RequeueAfter, tt.wait)
			}
			if got := f.env().Status.LifecycleState; got != v1alpha1.StateRestorationFailed {
				t.Errorf("state = %s; retry must wait out the backoff first", got)
			}
		})
	}
}

func TestReconciler_Active_NewTagRollsOutAndDropsStaleDigest(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()

	env := f.env()
	env.Status.ImageDigest = "sha256:old"
	if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	env = f.env()
	env.Spec.Image.Tag = "pr-1-def"
	if err := testEnv.Client.Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}

	f.reconcile()
	img := f.deployment(f.name).Spec.Template.Spec.Containers[0].Image
	if want := "registry.test:5000/app:pr-1-def"; img != want {
		t.Errorf("image = %q, want %q (a stale digest would pin the old image)", img, want)
	}
	f.markReady(f.name)
	f.reconcile()
	env = f.env()
	if env.Status.ObservedGeneration != env.Generation {
		t.Errorf("rollout not recorded: observed=%d generation=%d", env.Status.ObservedGeneration, env.Generation)
	}
}

func TestReconciler_Terminating_DeletesNamespaceThenRemovesFinalizer(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()

	if err := testEnv.Client.Delete(context.Background(), f.env()); err != nil {
		t.Fatal(err)
	}
	res := f.reconcile()
	if res.RequeueAfter == 0 {
		t.Fatalf("must wait while the namespace is still terminating")
	}
	if got := f.env(); len(got.Finalizers) == 0 {
		t.Fatalf("finalizer removed before the namespace was gone")
	}

	f.forceDeleteNamespace()
	f.reconcile()
	eventually(t, "environment to be deleted", func() bool {
		err := testEnv.Client.Get(context.Background(), types.NamespacedName{Name: f.name}, &v1alpha1.Environment{})
		return client.IgnoreNotFound(err) == nil && err != nil
	})
	if f.admitter.released.Load() == 0 {
		t.Errorf("capacity slot not released on termination")
	}
}

func TestReconciler_Terminating_StateChangeDeletesEnvironment(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	f.setState(v1alpha1.StateTerminating) // what the lifecycle manager does on TTL expiry

	f.reconcile()
	if f.env().DeletionTimestamp.IsZero() {
		t.Fatalf("TERMINATING state must trigger deletion of the Environment itself")
	}
}

func TestReconciler_Restoring_NewCommitMidRestoreIsAppliedNotLost(t *testing.T) {
	f := newFixture(t)
	f.provisionToActive()
	env := f.env()
	env.Status.ImageDigest = "sha256:old"
	if err := testEnv.Client.Status().Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	f.setState(v1alpha1.StateWarmHibernated)
	f.reconcile()
	f.podsGone()
	f.setState(v1alpha1.StateRestoring)
	f.reconcile() // restore in flight, pinned to the old digest

	// A synchronize webhook lands mid-restore.
	env = f.env()
	env.Spec.Image.Tag = "pr-1-newcommit"
	if err := testEnv.Client.Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	f.reconcile()
	if img := f.deployment(f.name).Spec.Template.Spec.Containers[0].Image; img != "registry.test:5000/app:pr-1-newcommit" {
		t.Fatalf("restore kept the old image %q; the new commit was lost", img)
	}
	f.markReady(f.name)
	f.reconcile()
	env = f.env()
	if env.Status.LifecycleState != v1alpha1.StateActive || env.Status.ObservedGeneration != env.Generation {
		t.Fatalf("state=%s observed=%d generation=%d", env.Status.LifecycleState, env.Status.ObservedGeneration, env.Generation)
	}
}
