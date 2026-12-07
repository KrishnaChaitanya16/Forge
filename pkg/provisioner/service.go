package provisioner

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
)

// GatewayServiceName is the in-namespace alias for the shared gateway.
const GatewayServiceName = "forge-gateway"

// GatewayServicePort is the port the shared gateway Service listens on (the chart
// maps it to the gateway container's port). The Ingress backend must use the
// Service port, not the container port.
const GatewayServicePort = 80

// EnsureService creates or updates the app Service (named env.Name).
func (p *Provisioner) EnsureService(ctx context.Context, env *v1alpha1.Environment, nsName string) error {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: env.Name, Namespace: nsName}}
	_, err := controllerutil.CreateOrUpdate(ctx, p.client, svc, func() error {
		if svc.Labels == nil {
			svc.Labels = map[string]string{}
		}
		svc.Labels[v1alpha1.ForgeLabel] = env.Name
		svc.Labels[v1alpha1.ForgeOwnedLabel] = "true"
		svc.Spec.Selector = map[string]string{v1alpha1.ForgeLabel: env.Name}
		svc.Spec.Ports = []corev1.ServicePort{{
			Name: "http", Port: 80, TargetPort: intstr.FromInt32(appPort(env)), Protocol: corev1.ProtocolTCP,
		}}
		return nil
	})
	if err != nil {
		return fmt.Errorf("ensure service %s/%s: %w", nsName, env.Name, err)
	}
	return nil
}

// DeleteService removes the app Service; a missing Service is not an error.
func (p *Provisioner) DeleteService(ctx context.Context, env *v1alpha1.Environment, nsName string) error {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: env.Name, Namespace: nsName}}
	if err := client.IgnoreNotFound(p.client.Delete(ctx, svc)); err != nil {
		return fmt.Errorf("delete service %s/%s: %w", nsName, env.Name, err)
	}
	return nil
}

// EnsureIngress routes the preview hostname to the shared gateway. An Ingress can
// only reference Services in its own namespace, so an ExternalName Service aliases
// the gateway. It is never deleted during hibernation: if the hostname stopped
// resolving the wake-up request could never reach the gateway.
func (p *Provisioner) EnsureIngress(ctx context.Context, env *v1alpha1.Environment, nsName string) error {
	if env.Status.PreviewURL == "" {
		return fmt.Errorf("ensure ingress: previewURL not set")
	}
	alias := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: GatewayServiceName, Namespace: nsName}}
	if _, err := controllerutil.CreateOrUpdate(ctx, p.client, alias, func() error {
		alias.Spec.Type = corev1.ServiceTypeExternalName
		alias.Spec.ExternalName = fmt.Sprintf("%s.%s.svc.cluster.local", GatewayServiceName, p.gatewayNamespace)
		return nil
	}); err != nil {
		return fmt.Errorf("ensure gateway alias in %s: %w", nsName, err)
	}

	pathType := networkingv1.PathTypePrefix
	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: env.Name, Namespace: nsName}}
	if _, err := controllerutil.CreateOrUpdate(ctx, p.client, ing, func() error {
		ing.Spec.Rules = []networkingv1.IngressRule{{
			Host: env.Status.PreviewURL,
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{
					Path: "/", PathType: &pathType,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: GatewayServiceName,
						Port: networkingv1.ServiceBackendPort{Number: GatewayServicePort},
					}},
				}},
			}},
		}}
		return nil
	}); err != nil {
		return fmt.Errorf("ensure ingress %s/%s: %w", nsName, env.Name, err)
	}
	return nil
}
