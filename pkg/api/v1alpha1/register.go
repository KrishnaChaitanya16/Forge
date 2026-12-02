package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

// Group, version and kind names.
const (
	ForgeGroup      = "forge.dev"
	ForgeVersion    = "v1alpha1"
	EnvironmentKind = "Environment"
)

var (
	// GroupVersion is the API group/version of Forge resources.
	GroupVersion = schema.GroupVersion{Group: ForgeGroup, Version: ForgeVersion}
	// SchemeGroupVersion is an alias of GroupVersion.
	SchemeGroupVersion = GroupVersion
	// SchemeBuilder registers the Forge types.
	SchemeBuilder = &scheme.Builder{GroupVersion: GroupVersion}
	// AddToScheme adds the Forge types to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme

	// GroupVersionKind is required by metav1.NewControllerRef so the Environment
	// can own its Namespace; without it cascade deletion silently does not happen.
	GroupVersionKind = GroupVersion.WithKind(EnvironmentKind)
	// EnvironmentGroupVersionKind is an alias of GroupVersionKind.
	EnvironmentGroupVersionKind = GroupVersionKind
)

func init() {
	SchemeBuilder.Register(&Environment{}, &EnvironmentList{})
}
