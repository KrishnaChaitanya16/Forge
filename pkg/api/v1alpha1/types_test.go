package v1alpha1

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestConstants_AreDefined(t *testing.T) {
	states := map[LifecycleState]string{
		StateProvisioning: "PROVISIONING", StateActive: "ACTIVE", StateWarmHibernated: "WARM_HIBERNATED",
		StateDeepHibernated: "DEEP_HIBERNATED", StateRestoring: "RESTORING", StateTerminating: "TERMINATING",
		StateTerminated: "TERMINATED", StateProvisioningFailed: "PROVISIONING_FAILED",
		StateRestorationFailed: "RESTORATION_FAILED",
	}
	for got, want := range states {
		if string(got) != want {
			t.Errorf("state %q != %q", got, want)
		}
	}
	if MaxHibernatedWorkloads != 20 || ForgeOwnedLabel != "forge.dev/owned" || ForgeFinalizer != "forge.dev/cleanup" {
		t.Errorf("shared constants drifted from the LLD")
	}
	if GroupVersionKind.Kind != "Environment" || GroupVersionKind.Group != "forge.dev" {
		t.Errorf("GVK = %v", GroupVersionKind)
	}
}

func TestEnvironment_DeepCopy_IsolatesNestedData(t *testing.T) {
	now := metav1.Now()
	orig := &Environment{}
	orig.Name = "a-pr-1"
	orig.Status.HibernatedWorkloads = []HibernatedWorkload{{Kind: "Deployment", Name: "w", OriginalReplicas: 2}}
	orig.Status.UnmanagedWorkloads = []string{"StatefulSet/db"}
	orig.Status.Drift = &DriftStatus{CommitsBehind: 3, LastCheckedAt: &now}
	pred := true
	orig.Spec.Lifecycle.PredictiveWake = &pred

	cp := orig.DeepCopy()
	cp.Status.HibernatedWorkloads[0].OriginalReplicas = 9
	cp.Status.UnmanagedWorkloads[0] = "changed"
	cp.Status.Drift.CommitsBehind = 99
	*cp.Spec.Lifecycle.PredictiveWake = false

	if orig.Status.HibernatedWorkloads[0].OriginalReplicas != 2 || orig.Status.UnmanagedWorkloads[0] != "StatefulSet/db" ||
		orig.Status.Drift.CommitsBehind != 3 || !*orig.Spec.Lifecycle.PredictiveWake {
		t.Fatalf("DeepCopy shares memory with the original: %+v", orig.Status)
	}
}

func TestDriftStatus_GetLastRebuildAt_IsNilSafe(t *testing.T) {
	var d *DriftStatus
	if d.GetLastRebuildAt() != nil {
		t.Fatalf("nil receiver must return nil")
	}
}

func TestScheme_RegistersEnvironmentTypes(t *testing.T) {
	s := runtime.NewScheme()
	if err := AddToScheme(s); err != nil {
		t.Fatalf("AddToScheme: %v", err)
	}
	gvks, _, err := s.ObjectKinds(&Environment{})
	if err != nil {
		t.Fatalf("Environment not registered: %v", err)
	}
	if len(gvks) == 0 || gvks[0].Kind != "Environment" {
		t.Errorf("unexpected GVKs: %v", gvks)
	}
	gvks, _, err = s.ObjectKinds(&EnvironmentList{})
	if err != nil {
		t.Fatalf("EnvironmentList not registered: %v", err)
	}
	if len(gvks) == 0 || gvks[0].Kind != "EnvironmentList" {
		t.Errorf("unexpected GVKs: %v", gvks)
	}
}
