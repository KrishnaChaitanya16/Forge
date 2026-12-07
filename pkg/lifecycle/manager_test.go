package lifecycle

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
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

func ago(d time.Duration) *metav1.Time {
	t := metav1.NewTime(time.Now().Add(-d))
	return &t
}

// newEnv creates an ACTIVE Environment, applying mutate to spec and status.
func newEnv(t *testing.T, mutate func(*v1alpha1.Environment)) string {
	t.Helper()
	name := fmt.Sprintf("lc%d-pr-1", seq.Add(1))
	env := &v1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: v1alpha1.EnvironmentSpec{
			Repository: "app", PullRequest: 1, Owner: "dev",
			Image: v1alpha1.ImageSpec{Repository: "app", Tag: "t"},
		},
	}
	ctx := context.Background()
	if err := testEnv.Client.Create(ctx, env); err != nil {
		t.Fatalf("create: %v", err)
	}
	env.Status.LifecycleState = v1alpha1.StateActive
	env.Status.ActiveSince = ago(time.Hour)
	env.Status.LastActivityAt = ago(time.Minute)
	env.Status.ExpiresAt = func() *metav1.Time { x := metav1.NewTime(time.Now().Add(72 * time.Hour)); return &x }()
	mutate(env)
	spec := env.Spec
	status := env.Status
	if err := testEnv.Client.Get(ctx, types.NamespacedName{Name: name}, env); err != nil {
		t.Fatal(err)
	}
	env.Spec = spec
	if err := testEnv.Client.Update(ctx, env); err != nil {
		t.Fatalf("update spec: %v", err)
	}
	env.Status = status
	if err := testEnv.Client.Status().Update(ctx, env); err != nil {
		t.Fatalf("update status: %v", err)
	}
	return name
}

func state(t *testing.T, name string) v1alpha1.LifecycleState {
	t.Helper()
	env := &v1alpha1.Environment{}
	if err := testEnv.Client.Get(context.Background(), types.NamespacedName{Name: name}, env); err != nil {
		t.Fatal(err)
	}
	return env.Status.LifecycleState
}

func TestManager_Evaluate_TransitionsByIdleTimeAndPolicy(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*v1alpha1.Environment)
		want   v1alpha1.LifecycleState
	}{
		{"recently active stays active", func(e *v1alpha1.Environment) {}, v1alpha1.StateActive},
		{"idle past warm threshold hibernates warm", func(e *v1alpha1.Environment) {
			e.Status.LastActivityAt = ago(20 * time.Minute)
		}, v1alpha1.StateWarmHibernated},
		{"idle past deep threshold hibernates deep", func(e *v1alpha1.Environment) {
			e.Status.LastActivityAt = ago(3 * time.Hour)
		}, v1alpha1.StateDeepHibernated},
		{"pinned is never hibernated", func(e *v1alpha1.Environment) {
			e.Spec.Lifecycle.Priority = "pinned"
			e.Status.LastActivityAt = ago(10 * time.Hour)
		}, v1alpha1.StateActive},
		{"low priority overrides the warm threshold", func(e *v1alpha1.Environment) {
			e.Spec.Lifecycle.Priority = "low"
			e.Status.LastActivityAt = ago(6 * time.Minute)
		}, v1alpha1.StateWarmHibernated},
		{"high priority tolerates longer idle", func(e *v1alpha1.Environment) {
			e.Spec.Lifecycle.Priority = "high"
			e.Status.LastActivityAt = ago(20 * time.Minute)
		}, v1alpha1.StateActive},
		{"never-visited environment falls back to ActiveSince", func(e *v1alpha1.Environment) {
			e.Status.LastActivityAt = nil
			e.Status.ActiveSince = ago(30 * time.Minute)
		}, v1alpha1.StateWarmHibernated},
		{"blocked hibernation is skipped (no flapping)", func(e *v1alpha1.Environment) {
			e.Status.LastActivityAt = ago(3 * time.Hour)
			e.Status.HibernationBlocked = true
		}, v1alpha1.StateActive},
		{"grace period after restore suppresses hibernation", func(e *v1alpha1.Environment) {
			e.Status.LastActivityAt = ago(20 * time.Minute)
			e.Status.RestoredAt = ago(30 * time.Second)
		}, v1alpha1.StateActive},
		{"expired TTL terminates even a pinned environment", func(e *v1alpha1.Environment) {
			e.Spec.Lifecycle.Priority = "pinned"
			e.Status.ExpiresAt = ago(time.Minute)
		}, v1alpha1.StateTerminating},
		{"warm-hibernated past the deep threshold escalates to deep", func(e *v1alpha1.Environment) {
			e.Status.LifecycleState = v1alpha1.StateWarmHibernated
			e.Status.LastActivityAt = ago(3 * time.Hour)
		}, v1alpha1.StateDeepHibernated},
		{"warm-hibernated within the deep threshold stays warm", func(e *v1alpha1.Environment) {
			e.Status.LifecycleState = v1alpha1.StateWarmHibernated
			e.Status.LastActivityAt = ago(30 * time.Minute)
		}, v1alpha1.StateWarmHibernated},
		{"pinned warm-hibernated environment is never deepened", func(e *v1alpha1.Environment) {
			e.Spec.Lifecycle.Priority = "pinned"
			e.Status.LifecycleState = v1alpha1.StateWarmHibernated
			e.Status.LastActivityAt = ago(10 * time.Hour)
		}, v1alpha1.StateWarmHibernated},
		{"deep-hibernated stays deep", func(e *v1alpha1.Environment) {
			e.Status.LifecycleState = v1alpha1.StateDeepHibernated
			e.Status.LastActivityAt = ago(10 * time.Hour)
		}, v1alpha1.StateDeepHibernated},
		{"restoring environments are not evaluated for idleness", func(e *v1alpha1.Environment) {
			e.Status.LifecycleState = v1alpha1.StateRestoring
			e.Status.LastActivityAt = ago(10 * time.Hour)
		}, v1alpha1.StateRestoring},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newEnv(t, tt.mutate)
			NewManager(testEnv.Client, time.Minute).Evaluate(context.Background())
			if got := state(t, name); got != tt.want {
				t.Errorf("state = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestManager_Evaluate_PredictiveWake(t *testing.T) {
	predictive := func(e *v1alpha1.Environment) {
		e.Spec.Lifecycle.PredictiveWakeTTL = "10m"
		e.Status.RestorationTrigger = v1alpha1.TriggerPredictive
	}
	tests := []struct {
		name        string
		mutate      func(*v1alpha1.Environment)
		want        v1alpha1.LifecycleState
		wantTrigger string
	}{
		{"no traffic within the predictive TTL stays up", func(e *v1alpha1.Environment) {
			predictive(e)
			e.Status.RestoredAt = ago(5 * time.Minute)
			e.Status.LastActivityAt = ago(5 * time.Minute)
		}, v1alpha1.StateActive, v1alpha1.TriggerPredictive},
		{"no traffic past the predictive TTL hibernates (a miss)", func(e *v1alpha1.Environment) {
			predictive(e)
			e.Status.RestoredAt = ago(11 * time.Minute)
			e.Status.LastActivityAt = ago(11 * time.Minute)
		}, v1alpha1.StateWarmHibernated, v1alpha1.TriggerPredictive},
		{"traffic arrived: trigger cleared (a hit)", func(e *v1alpha1.Environment) {
			predictive(e)
			e.Status.RestoredAt = ago(5 * time.Minute)
			e.Status.LastActivityAt = ago(time.Minute)
		}, v1alpha1.StateActive, v1alpha1.TriggerReactive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newEnv(t, tt.mutate)
			NewManager(testEnv.Client, time.Minute).Evaluate(context.Background())
			env := &v1alpha1.Environment{}
			if err := testEnv.Client.Get(context.Background(), client.ObjectKey{Name: name}, env); err != nil {
				t.Fatal(err)
			}
			if env.Status.LifecycleState != tt.want || env.Status.RestorationTrigger != tt.wantTrigger {
				t.Errorf("state=%s trigger=%q, want %s / %q",
					env.Status.LifecycleState, env.Status.RestorationTrigger, tt.want, tt.wantTrigger)
			}
		})
	}
}

func TestHibernationThresholds_PriorityOverridesSpecFields(t *testing.T) {
	tests := []struct {
		priority   string
		warm, deep time.Duration
	}{
		{"high", 30 * time.Minute, 4 * time.Hour},
		{"low", 5 * time.Minute, 30 * time.Minute},
		{"normal", 15 * time.Minute, 2 * time.Hour},
		{"", 15 * time.Minute, 2 * time.Hour},
	}
	for _, tt := range tests {
		warm, deep := HibernationThresholds(v1alpha1.LifecyclePolicy{
			Priority: tt.priority, WarmHibernateAfter: "15m", DeepHibernateAfter: "2h",
		})
		if warm != tt.warm || deep != tt.deep {
			t.Errorf("priority %q: got %s/%s, want %s/%s", tt.priority, warm, deep, tt.warm, tt.deep)
		}
	}
}

func TestGracePeriod_IsShorterThanSmallestWarmThreshold(t *testing.T) {
	warm, _ := HibernationThresholds(v1alpha1.LifecyclePolicy{Priority: "low"})
	if v1alpha1.GracePeriod >= warm {
		t.Fatalf("GracePeriod %s must stay below the low-priority warm threshold %s, or low-priority "+
			"environments could never hibernate after a restore", v1alpha1.GracePeriod, warm)
	}
}
