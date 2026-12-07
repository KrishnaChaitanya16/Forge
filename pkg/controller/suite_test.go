package controller

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
	"github.com/KrishnaChaitanya16/Forge/pkg/testutil"
)

var (
	testEnv *testutil.Env
	seq     atomic.Int32
)

func TestMain(m *testing.M) {
	var err error
	testEnv, err = testutil.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = testEnv.Stop()
	os.Exit(code)
}

// countingAdmitter records capacity releases.
type countingAdmitter struct{ released, admits atomic.Int32 }

func (a *countingAdmitter) Admit(context.Context, string, string) error {
	a.admits.Add(1)
	return nil
}
func (a *countingAdmitter) HasFreeSlot(context.Context) (bool, error) { return true, nil }
func (a *countingAdmitter) Release(string)                            { a.released.Add(1) }

type fixture struct {
	t        *testing.T
	r        *EnvironmentReconciler
	admitter *countingAdmitter
	name     string
	ns       string
}

// newFixture creates an Environment and a reconciler wired to the real API server.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	name := fmt.Sprintf("app%d-pr-%d", seq.Add(1), 1)
	adm := &countingAdmitter{}
	f := &fixture{
		t: t, admitter: adm, name: name, ns: "forge-" + name,
		r: &EnvironmentReconciler{
			Client:         testEnv.Client,
			Domain:         "dev.local",
			Provisioner:    provisioner.New(testEnv.Client, "forge-system", "registry.test:5000"),
			CapacityWorker: adm,
		},
	}
	env := &v1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: v1alpha1.EnvironmentSpec{
			Repository: "app", PullRequest: 1, Owner: "dev",
			Image: v1alpha1.ImageSpec{Repository: "app", Tag: "pr-1-abc"},
		},
	}
	if err := testEnv.Client.Create(context.Background(), env); err != nil {
		t.Fatalf("create environment: %v", err)
	}
	t.Cleanup(func() { f.cleanup() })
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	env := &v1alpha1.Environment{}
	if err := testEnv.Client.Get(ctx, types.NamespacedName{Name: f.name}, env); err != nil {
		return
	}
	env.Finalizers = nil
	_ = testEnv.Client.Update(ctx, env)
	_ = testEnv.Client.Delete(ctx, env)
}

func (f *fixture) reconcile() ctrl.Result {
	f.t.Helper()
	res, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: f.name}})
	if err != nil {
		f.t.Fatalf("reconcile: %v", err)
	}
	return res
}

func (f *fixture) env() *v1alpha1.Environment {
	f.t.Helper()
	env := &v1alpha1.Environment{}
	if err := testEnv.Client.Get(context.Background(), types.NamespacedName{Name: f.name}, env); err != nil {
		f.t.Fatalf("get environment: %v", err)
	}
	return env
}

// markReady simulates the Deployment controller (envtest runs none).
func (f *fixture) markReady(name string) {
	f.t.Helper()
	ctx := context.Background()
	d := &appsv1.Deployment{}
	if err := testEnv.Client.Get(ctx, client.ObjectKey{Namespace: f.ns, Name: name}, d); err != nil {
		f.t.Fatalf("get deployment %s: %v", name, err)
	}
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	d.Status.ObservedGeneration = d.Generation
	d.Status.Replicas = want
	d.Status.ReadyReplicas = want
	if err := testEnv.Client.Status().Update(ctx, d); err != nil {
		f.t.Fatalf("mark deployment ready: %v", err)
	}
}

// provisionToActive drives a fresh Environment to ACTIVE.
func (f *fixture) provisionToActive() {
	f.t.Helper()
	f.reconcile() // finalizer
	f.reconcile() // provisioning: creates everything, not ready
	f.markReady(f.name)
	f.reconcile() // ACTIVE
	if got := f.env().Status.LifecycleState; got != v1alpha1.StateActive {
		f.t.Fatalf("state after provisioning = %s, want ACTIVE", got)
	}
}

// setState patches the lifecycle state, as the lifecycle manager or API would.
func (f *fixture) setState(state v1alpha1.LifecycleState) {
	f.t.Helper()
	env := f.env()
	patch := client.MergeFrom(env.DeepCopy())
	env.Status.LifecycleState = state
	if err := testEnv.Client.Status().Patch(context.Background(), env, patch); err != nil {
		f.t.Fatalf("set state %s: %v", state, err)
	}
}

func (f *fixture) deployment(name string) *appsv1.Deployment {
	f.t.Helper()
	d := &appsv1.Deployment{}
	if err := testEnv.Client.Get(context.Background(), client.ObjectKey{Namespace: f.ns, Name: name}, d); err != nil {
		f.t.Fatalf("get deployment %s: %v", name, err)
	}
	return d
}

func (f *fixture) addUserDeployment(name string, replicas int32) {
	f.t.Helper()
	labels := map[string]string{"app": name}
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: f.ns},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox"}}},
			},
		},
	}
	if err := testEnv.Client.Create(context.Background(), d); err != nil {
		f.t.Fatalf("create user deployment: %v", err)
	}
}

func (f *fixture) addCronJob(name string) {
	f.t.Helper()
	c := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: f.ns},
		Spec: batchv1.CronJobSpec{
			Schedule: "*/5 * * * *",
			JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{
				Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					Containers:    []corev1.Container{{Name: "c", Image: "busybox"}},
				}},
			}},
		},
	}
	if err := testEnv.Client.Create(context.Background(), c); err != nil {
		f.t.Fatalf("create cronjob: %v", err)
	}
}

func (f *fixture) addHPA(name, target string) {
	f.t.Helper()
	min := int32(2)
	h := &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: f.ns},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: target},
			MinReplicas:    &min,
			MaxReplicas:    5,
		},
	}
	if err := testEnv.Client.Create(context.Background(), h); err != nil {
		f.t.Fatalf("create hpa: %v", err)
	}
}

func (f *fixture) exists(obj client.Object, name string) bool {
	f.t.Helper()
	err := testEnv.Client.Get(context.Background(), client.ObjectKey{Namespace: f.ns, Name: name}, obj)
	if err == nil {
		return true
	}
	if client.IgnoreNotFound(err) != nil {
		f.t.Fatalf("get %s: %v", name, err)
	}
	return false
}

// forceDeleteNamespace finalizes a namespace the way the (absent) namespace
// controller would, so termination tests can complete.
func (f *fixture) forceDeleteNamespace() {
	f.t.Helper()
	cs, err := kubernetes.NewForConfig(testEnv.Config)
	if err != nil {
		f.t.Fatalf("clientset: %v", err)
	}
	ns, err := cs.CoreV1().Namespaces().Get(context.Background(), f.ns, metav1.GetOptions{})
	if err != nil {
		return
	}
	ns.Spec.Finalizers = nil
	if _, err := cs.CoreV1().Namespaces().Finalize(context.Background(), ns, metav1.UpdateOptions{}); err != nil {
		f.t.Fatalf("finalize namespace: %v", err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// podsGone simulates the Deployment controller after hibernation: no Pod is Ready.
func (f *fixture) podsGone() {
	f.t.Helper()
	ctx := context.Background()
	var deps appsv1.DeploymentList
	if err := testEnv.Client.List(ctx, &deps, client.InNamespace(f.ns)); err != nil {
		f.t.Fatalf("list deployments: %v", err)
	}
	for i := range deps.Items {
		d := &deps.Items[i]
		d.Status.ReadyReplicas = 0
		d.Status.Replicas = 0
		if err := testEnv.Client.Status().Update(ctx, d); err != nil {
			f.t.Fatalf("clear deployment status: %v", err)
		}
	}
}
