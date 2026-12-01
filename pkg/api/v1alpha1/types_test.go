package v1alpha1

import (
	"testing"
)

func TestDefaultsAndConstants(t *testing.T) {
	if MaxHibernatedWorkloads != 20 {
		t.Errorf("MaxHibernatedWorkloads = %d, want 20", MaxHibernatedWorkloads)
	}
	if ForgeOwnedLabel != "forge.dev/owned" {
		t.Errorf("ForgeOwnedLabel = %q, want forge.dev/owned", ForgeOwnedLabel)
	}
	if EnvironmentGroupVersionKind.Group != ForgeGroup {
		t.Errorf("GVK group = %q, want %q", EnvironmentGroupVersionKind.Group, ForgeGroup)
	}
}

func TestDeepCopy(t *testing.T) {
	original := &Environment{}
	original.Name = "test-env"
	original.Status.LifecycleState = StateActive
	original.Status.HibernatedWorkloads = []HibernatedWorkload{
		{Kind: "Deployment", Name: "app", OriginalReplicas: 2, ForgeOwned: true},
	}
	original.Status.UnmanagedWorkloads = []string{"user-deploy"}

	copy := original.DeepCopy()

	if copy.Name != original.Name {
		t.Errorf("DeepCopy name = %q, want %q", copy.Name, original.Name)
	}
	if copy.Status.LifecycleState != StateActive {
		t.Errorf("DeepCopy state = %q, want ACTIVE", copy.Status.LifecycleState)
	}

	// Mutating copy must not affect original
	copy.Status.HibernatedWorkloads[0].Name = "mutated"
	if original.Status.HibernatedWorkloads[0].Name == "mutated" {
		t.Error("DeepCopy did not deep-copy HibernatedWorkloads slice")
	}

	copy.Status.UnmanagedWorkloads[0] = "mutated"
	if original.Status.UnmanagedWorkloads[0] == "mutated" {
		t.Error("DeepCopy did not deep-copy UnmanagedWorkloads slice")
	}
}

func TestAllStatesAreDefined(t *testing.T) {
	states := []LifecycleState{
		StateProvisioning,
		StateActive,
		StateWarmHibernated,
		StateDeepHibernated,
		StateRestoring,
		StateRestorationFailed,
		StateTerminating,
		StateTerminated,
		StateProvisioningFailed,
	}
	for _, s := range states {
		if s == "" {
			t.Error("empty LifecycleState constant found")
		}
	}
}
