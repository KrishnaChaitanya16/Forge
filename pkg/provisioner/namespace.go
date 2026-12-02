package provisioner

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
)

// quotaMultiplier sizes the namespace quota relative to the primary Deployment so
// a user-added workload or two still fits.
const quotaMultiplier = 4

// ErrInvalidSpec marks a spec the operator can never satisfy; retrying will not help.
var ErrInvalidSpec = errors.New("invalid environment spec")

// NamespaceName is the managed namespace for an environment.
func NamespaceName(env *v1alpha1.Environment) string { return "forge-" + env.Name }

// EnsureNamespace creates the environment's namespace, owned by the Environment.
func (p *Provisioner) EnsureNamespace(ctx context.Context, env *v1alpha1.Environment) (*corev1.Namespace, error) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}}
	_, err := controllerutil.CreateOrUpdate(ctx, p.client, ns, func() error {
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels[v1alpha1.ForgeLabel] = env.Name
		ns.Labels[v1alpha1.ForgeManagedLabel] = "true"
		// Without the owner reference the namespace is never garbage-collected.
		return controllerutil.SetControllerReference(env, ns, p.client.Scheme())
	})
	if err != nil {
		return nil, fmt.Errorf("ensure namespace %s: %w", ns.Name, err)
	}
	return ns, nil
}

// DeleteNamespace requests (asynchronous) namespace deletion.
func (p *Provisioner) DeleteNamespace(ctx context.Context, nsName string) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}
	if err := p.client.Delete(ctx, ns); err != nil {
		return fmt.Errorf("delete namespace %s: %w", nsName, err)
	}
	return nil
}

// NamespaceExists reports whether the namespace is still present (including Terminating).
func (p *Provisioner) NamespaceExists(ctx context.Context, nsName string) (bool, error) {
	err := p.client.Get(ctx, types.NamespacedName{Name: nsName}, &corev1.Namespace{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get namespace %s: %w", nsName, err)
	}
	return true, nil
}

// EnsureResourceQuota applies a ResourceQuota and a LimitRange derived from the spec.
func (p *Provisioner) EnsureResourceQuota(ctx context.Context, env *v1alpha1.Environment, nsName string) error {
	res, err := resolveResources(env)
	if err != nil {
		return err
	}
	cpu := func(q resource.Quantity) resource.Quantity {
		return *resource.NewMilliQuantity(q.MilliValue()*quotaMultiplier, resource.DecimalSI)
	}
	mem := func(q resource.Quantity) resource.Quantity {
		return *resource.NewQuantity(q.Value()*quotaMultiplier, resource.BinarySI)
	}

	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "forge-quota", Namespace: nsName}}
	if _, err := controllerutil.CreateOrUpdate(ctx, p.client, quota, func() error {
		quota.Spec.Hard = corev1.ResourceList{
			corev1.ResourceRequestsCPU:    cpu(res.Requests[corev1.ResourceCPU]),
			corev1.ResourceRequestsMemory: mem(res.Requests[corev1.ResourceMemory]),
			corev1.ResourceLimitsCPU:      cpu(res.Limits[corev1.ResourceCPU]),
			corev1.ResourceLimitsMemory:   mem(res.Limits[corev1.ResourceMemory]),
			corev1.ResourcePods:           resource.MustParse("20"),
		}
		return nil
	}); err != nil {
		return fmt.Errorf("ensure resourcequota in %s: %w", nsName, err)
	}

	lr := &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Name: "forge-limits", Namespace: nsName}}
	if _, err := controllerutil.CreateOrUpdate(ctx, p.client, lr, func() error {
		lr.Spec.Limits = []corev1.LimitRangeItem{{
			Type:           corev1.LimitTypeContainer,
			DefaultRequest: res.Requests,
			Default:        res.Limits,
		}}
		return nil
	}); err != nil {
		return fmt.Errorf("ensure limitrange in %s: %w", nsName, err)
	}
	return nil
}

// EnsureNetworkPolicies applies default-deny plus the gateway-ingress and DNS-egress allows.
func (p *Provisioner) EnsureNetworkPolicies(ctx context.Context, _ *v1alpha1.Environment, nsName string) error {
	for _, want := range []*networkingv1.NetworkPolicy{
		defaultDenyPolicy(nsName),
		allowGatewayIngressPolicy(nsName, p.gatewayNamespace),
		allowDNSEgressPolicy(nsName),
	} {
		spec := want.Spec
		pol := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: want.Name, Namespace: nsName}}
		if _, err := controllerutil.CreateOrUpdate(ctx, p.client, pol, func() error {
			pol.Spec = spec
			return nil
		}); err != nil {
			return fmt.Errorf("ensure networkpolicy %s/%s: %w", nsName, want.Name, err)
		}
	}
	return nil
}

func defaultDenyPolicy(nsName string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "default-deny", Namespace: nsName},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
		},
	}
}

func allowGatewayIngressPolicy(nsName, gatewayNS string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "allow-gateway-ingress", Namespace: nsName},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": gatewayNS},
					},
				}},
			}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}
}

func allowDNSEgressPolicy(nsName string) *networkingv1.NetworkPolicy {
	port53 := intstr.FromInt32(53)
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "allow-dns-egress", Namespace: nsName},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: &port53, Protocol: &udp},
					{Port: &port53, Protocol: &tcp},
				},
			}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
		},
	}
}

// resolveResources parses the spec resources, applying CRD defaults when a field
// is empty (the API server normally defaults them; this guards direct callers).
func resolveResources(env *v1alpha1.Environment) (corev1.ResourceRequirements, error) {
	r := env.Spec.Resources
	pick := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	parse := func(field, v string) (resource.Quantity, error) {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return q, fmt.Errorf("%w: %s %q: %v", ErrInvalidSpec, field, v, err)
		}
		return q, nil
	}
	cpuReq, err := parse("cpuRequest", pick(r.CPURequest, "200m"))
	if err != nil {
		return corev1.ResourceRequirements{}, err
	}
	cpuLim, err := parse("cpuLimit", pick(r.CPULimit, "500m"))
	if err != nil {
		return corev1.ResourceRequirements{}, err
	}
	memReq, err := parse("memoryRequest", pick(r.MemoryRequest, "256Mi"))
	if err != nil {
		return corev1.ResourceRequirements{}, err
	}
	memLim, err := parse("memoryLimit", pick(r.MemoryLimit, "512Mi"))
	if err != nil {
		return corev1.ResourceRequirements{}, err
	}
	if cpuReq.Cmp(cpuLim) > 0 || memReq.Cmp(memLim) > 0 {
		return corev1.ResourceRequirements{}, fmt.Errorf("%w: resource requests must not exceed limits", ErrInvalidSpec)
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: cpuReq, corev1.ResourceMemory: memReq},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: cpuLim, corev1.ResourceMemory: memLim},
	}, nil
}
