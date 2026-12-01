package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

var (
	SchemeGroupVersion = schema.GroupVersion{Group: ForgeGroup, Version: ForgeVersion}
	SchemeBuilder      = &scheme.Builder{GroupVersion: SchemeGroupVersion}
	AddToScheme        = SchemeBuilder.AddToScheme

	EnvironmentGroupVersionKind = schema.GroupVersionKind{
		Group:   ForgeGroup,
		Version: ForgeVersion,
		Kind:    EnvironmentKind,
	}
)

func init() {
	SchemeBuilder.Register(&Environment{}, &EnvironmentList{})
}
