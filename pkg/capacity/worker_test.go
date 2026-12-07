package capacity

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func scheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(s)
	return s
}

func makeEnv(name string, state v1alpha1.LifecycleState, priority string, activityOffsetMinutes int) *v1alpha1.Environment {
	t := metav1.NewTime(time.Now().Add(-time.Duration(activityOffsetMinutes) * time.Minute))
	env := &v1alpha1.Environment{}
	env.Name = name
	env.Spec.Lifecycle.Priority = priority
	env.Status.LifecycleState = state
	env.Status.LastActivityAt = &t
	return env
}

func TestWorker_AdmitUnderCapacity(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).Build()
	w := NewWorker(c, 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	if err := w.Admit(ctx, "env-1", v1alpha1.PriorityNormal); err != nil {
		t.Fatalf("Admit under capacity: %v", err)
	}
}

func TestWorker_HasFreeSlot_True(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(scheme()).Build()
	w := NewWorker(c, 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	ok, err := w.HasFreeSlot(ctx)
	if err != nil {
		t.Fatalf("HasFreeSlot: %v", err)
	}
	if !ok {
		t.Error("expected free slot with 0 active environments")
	}
}

func TestWorker_HasFreeSlot_False(t *testing.T) {
	envs := make([]runtime.Object, 3)
	for i := range envs {
		e := makeEnv(fmt.Sprintf("env-%d", i), v1alpha1.StateActive, v1alpha1.PriorityNormal, i)
		envs[i] = e
	}
	c := fake.NewClientBuilder().WithScheme(scheme()).WithRuntimeObjects(envs...).Build()
	w := NewWorker(c, 3) // maxActive = 3, all 3 slots taken
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	ok, err := w.HasFreeSlot(ctx)
	if err != nil {
		t.Fatalf("HasFreeSlot: %v", err)
	}
	if ok {
		t.Error("expected no free slot with 3/3 active")
	}
}

func TestWorker_AdmitAtCapacity_EvictsLowPriority(t *testing.T) {
	// 2 active low-priority envs, maxActive=2, admit a normal-priority one
	env0 := makeEnv("low-0", v1alpha1.StateActive, v1alpha1.PriorityLow, 10)
	env1 := makeEnv("low-1", v1alpha1.StateActive, v1alpha1.PriorityLow, 5)

	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		WithObjects(env0, env1).
		Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	if err := w.Admit(ctx, "new-normal", v1alpha1.PriorityNormal); err != nil {
		t.Fatalf("Admit should evict a low env: %v", err)
	}
}

func TestWorker_AdmitAtCapacity_AllPinned_ReturnsError(t *testing.T) {
	env0 := makeEnv("pinned-0", v1alpha1.StateActive, v1alpha1.PriorityPinned, 10)
	env1 := makeEnv("pinned-1", v1alpha1.StateActive, v1alpha1.PriorityPinned, 5)

	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		WithObjects(env0, env1).
		Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	err := w.Admit(ctx, "new-env", v1alpha1.PriorityNormal)
	if err == nil {
		t.Fatal("expected error when all slots are pinned")
	}
}

func TestWorker_Release_NonBlocking(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(scheme()).Build()
	w := NewWorker(c, 10)
	// Release without calling Run — must not block
	done := make(chan struct{})
	go func() {
		w.Release("env-1")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Release blocked without Run running")
	}
}

func TestWorker_EvictionPicksOldestAmongEqualPriority(t *testing.T) {
	// Two low-priority envs — older one (10m ago) should be evicted first
	older := makeEnv("older", v1alpha1.StateActive, v1alpha1.PriorityLow, 10)
	newer := makeEnv("newer", v1alpha1.StateActive, v1alpha1.PriorityLow, 1)

	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		WithObjects(older, newer).
		Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	victim, err := w.pickEvictionVictim(ctx, v1alpha1.PriorityNormal)
	if err != nil {
		t.Fatalf("pickEvictionVictim: %v", err)
	}
	if victim == nil {
		t.Fatal("expected a victim")
	}
	if victim.Name != "older" {
		t.Errorf("expected victim=older, got %s", victim.Name)
	}
}

func TestWorker_Admit_ReturnsErrOnCtxCancel(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(scheme()).Build()
	w := NewWorker(c, 10)
	// Do NOT start Run — Admit will block until ctx cancelled.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := w.Admit(ctx, "env-1", v1alpha1.PriorityNormal)
	if err == nil {
		t.Fatal("expected error on ctx cancellation, got nil")
	}
}

func TestWorker_ConcurrentAdmits_Serialised(t *testing.T) {
	// 10 goroutines all admit simultaneously — none should race.
	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		Build()
	w := NewWorker(c, 20) // generous cap so no eviction
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	const n = 10
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			errs <- w.Admit(ctx, fmt.Sprintf("env-%d", i), v1alpha1.PriorityNormal)
		}(i)
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Errorf("concurrent Admit %d: %v", i, err)
		}
	}
}

func TestWorker_Release_AllowsNextAdmit(t *testing.T) {
	// Fill to capacity, release one slot, verify HasFreeSlot returns true.
	env0 := makeEnv("e0", v1alpha1.StateActive, v1alpha1.PriorityNormal, 5)
	env1 := makeEnv("e1", v1alpha1.StateActive, v1alpha1.PriorityNormal, 3)
	c := fake.NewClientBuilder().
		WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.Environment{}).
		WithObjects(env0, env1).
		Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	// Confirm full
	ok, _ := w.HasFreeSlot(ctx)
	if ok {
		t.Fatal("expected no free slot with 2/2 active")
	}

	// Simulate env0 transitioning out of ACTIVE by patching its state
	patch := client.MergeFrom(env0.DeepCopy())
	env0.Status.LifecycleState = v1alpha1.StateWarmHibernated
	if err := c.Status().Patch(ctx, env0, patch); err != nil {
		t.Fatalf("patch env0 state: %v", err)
	}
	w.Release("e0")

	// Now there should be a free slot
	ok, err := w.HasFreeSlot(ctx)
	if err != nil {
		t.Fatalf("HasFreeSlot: %v", err)
	}
	if !ok {
		t.Error("expected free slot after Release")
	}
}

func TestWorker_AdmitAtCapacity_EqualPriority_ReturnsError(t *testing.T) {
	// Two normal envs fill capacity=2. A third normal cannot evict either.
	env0 := makeEnv("e0", v1alpha1.StateActive, v1alpha1.PriorityNormal, 10)
	env1 := makeEnv("e1", v1alpha1.StateActive, v1alpha1.PriorityNormal, 5)
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).WithObjects(env0, env1).Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	err := w.Admit(ctx, "e2", v1alpha1.PriorityNormal)
	if err == nil {
		t.Error("expected error admitting normal when all slots filled by equal-priority envs")
	}
}

func TestWorker_RestoringAndProvisioningCountAsActive(t *testing.T) {
	// RESTORING and PROVISIONING both count toward the active cap.
	env0 := makeEnv("e0", v1alpha1.StateRestoring, v1alpha1.PriorityNormal, 5)
	env1 := makeEnv("e1", v1alpha1.StateProvisioning, v1alpha1.PriorityNormal, 5)
	env1.Status.NamespaceName = "forge-e1" // holds resources, so it occupies a slot
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).WithObjects(env0, env1).Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	ok, err := w.HasFreeSlot(ctx)
	if err != nil {
		t.Fatalf("HasFreeSlot: %v", err)
	}
	if ok {
		t.Error("RESTORING+PROVISIONING should count as active, expected no free slot")
	}
}

func TestWorker_Admit_DoesNotCountTheRequesterAgainstItself(t *testing.T) {
	// maxActive=2 with one other active environment: the requester (already
	// PROVISIONING) must still be admitted. Counting it would cap capacity at N-1.
	other := makeEnv("other", v1alpha1.StateActive, v1alpha1.PriorityNormal, 5)
	self := makeEnv("self", v1alpha1.StateProvisioning, v1alpha1.PriorityNormal, 0)
	self.Status.NamespaceName = "forge-self"
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).WithObjects(other, self).Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	if err := w.Admit(ctx, "self", v1alpha1.PriorityNormal); err != nil {
		t.Fatalf("Admit refused with a free slot: %v", err)
	}
}

func TestWorker_Admit_WaitingEnvironmentsDoNotBlockEachOther(t *testing.T) {
	// One slot is free (1 of 2 used). Two environments are waiting for a slot and
	// hold no resources yet; neither may count against the other.
	active := makeEnv("active", v1alpha1.StateActive, v1alpha1.PriorityNormal, 5)
	waitA := makeEnv("wait-a", v1alpha1.StateProvisioning, v1alpha1.PriorityNormal, 0)
	waitB := makeEnv("wait-b", v1alpha1.StateProvisioning, v1alpha1.PriorityNormal, 0)
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).WithObjects(active, waitA, waitB).Build()
	w := NewWorker(c, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	if err := w.Admit(ctx, "wait-a", v1alpha1.PriorityNormal); err != nil {
		t.Fatalf("wait-a refused although a slot is free: %v", err)
	}
}

func TestWorker_HighPriorityEvictsNormal(t *testing.T) {
	// A high-priority admit should evict a normal-priority env when at capacity.
	env0 := makeEnv("e0", v1alpha1.StateActive, v1alpha1.PriorityNormal, 10)
	c := fake.NewClientBuilder().WithScheme(scheme()).WithStatusSubresource(&v1alpha1.Environment{}).WithObjects(env0).Build()
	w := NewWorker(c, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	if err := w.Admit(ctx, "e1", v1alpha1.PriorityHigh); err != nil {
		t.Errorf("high-priority admit should succeed via eviction: %v", err)
	}
}
