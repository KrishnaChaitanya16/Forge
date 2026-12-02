package provisioner

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/util"
)

const defaultPort int32 = 8080

func appPort(env *v1alpha1.Environment) int32 {
	if env.Spec.Image.Port == 0 {
		return defaultPort
	}
	return env.Spec.Image.Port
}

// imageRef prefers the immutable digest; the mutable tag is used only on first deploy.
func (p *Provisioner) imageRef(env *v1alpha1.Environment) string {
	if env.Status.ImageDigest != "" {
		return fmt.Sprintf("%s/%s@%s", p.registry, env.Spec.Image.Repository, env.Status.ImageDigest)
	}
	return fmt.Sprintf("%s/%s:%s", p.registry, env.Spec.Image.Repository, env.Spec.Image.Tag)
}

// EnsureDeployment creates or updates the environment's primary Deployment
// (named env.Name) with the given replica count.
func (p *Provisioner) EnsureDeployment(ctx context.Context, env *v1alpha1.Environment, nsName string, replicas int32) error {
	res, err := resolveResources(env)
	if err != nil {
		return err
	}
	port := appPort(env)
	selector := map[string]string{v1alpha1.ForgeLabel: env.Name}

	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: env.Name, Namespace: nsName}}
	_, err = controllerutil.CreateOrUpdate(ctx, p.client, dep, func() error {
		if dep.Labels == nil {
			dep.Labels = map[string]string{}
		}
		dep.Labels[v1alpha1.ForgeLabel] = env.Name
		// Without this label InventoryWorkloads classifies Forge's own Deployment as
		// user-owned and deep hibernation silently degrades to warm.
		dep.Labels[v1alpha1.ForgeOwnedLabel] = "true"

		dep.Spec.Replicas = &replicas
		// The selector is immutable once created; only set it on creation.
		if dep.CreationTimestamp.IsZero() {
			dep.Spec.Selector = &metav1.LabelSelector{MatchLabels: selector}
		}
		dep.Spec.Template = corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: selector},
			Spec: corev1.PodSpec{
				AutomountServiceAccountToken: util.BoolPtr(false),
				SecurityContext: &corev1.PodSecurityContext{
					RunAsNonRoot:   util.BoolPtr(true),
					SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
				},
				Containers: []corev1.Container{{
					Name:      "app",
					Image:     p.imageRef(env),
					Ports:     []corev1.ContainerPort{{ContainerPort: port}},
					Resources: res,
					SecurityContext: &corev1.SecurityContext{
						ReadOnlyRootFilesystem:   util.BoolPtr(true),
						AllowPrivilegeEscalation: util.BoolPtr(false),
						Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
					},
					// Tight probe: the readiness probe dominates wake latency, and
					// Forge is the one creating the Deployment so it can tune it.
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
							Path: "/health/ready", Port: intstr.FromInt32(port),
						}},
						InitialDelaySeconds: 1,
						PeriodSeconds:       1,
						FailureThreshold:    30,
					},
					LivenessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
							Path: "/health/live", Port: intstr.FromInt32(port),
						}},
						InitialDelaySeconds: 5,
						PeriodSeconds:       10,
					},
					VolumeMounts: []corev1.VolumeMount{{Name: "tmp", MountPath: "/tmp"}},
				}},
				Volumes: []corev1.Volume{{
					Name:         "tmp",
					VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
				}},
			},
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("ensure deployment %s/%s: %w", nsName, env.Name, err)
	}
	return nil
}

// IsDeploymentReady reports whether the named Deployment has all desired replicas
// Ready (not merely Running: a Running Pod that failed readiness would 502).
func (p *Provisioner) IsDeploymentReady(ctx context.Context, nsName, name string) (bool, error) {
	var d appsv1.Deployment
	if err := p.client.Get(ctx, client.ObjectKey{Namespace: nsName, Name: name}, &d); err != nil {
		return false, client.IgnoreNotFound(fmt.Errorf("get deployment %s/%s: %w", nsName, name, err))
	}
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	return want > 0 && d.Status.ObservedGeneration >= d.Generation && d.Status.ReadyReplicas >= want, nil
}

// ResolveImageDigest reads the running Pod's imageID — ground truth for what is
// running, unlike a registry query which reports where the tag points now.
// Returns "" (not an error) while no Pod is ready.
func (p *Provisioner) ResolveImageDigest(ctx context.Context, nsName, name string) (string, error) {
	var pods corev1.PodList
	if err := p.client.List(ctx, &pods, client.InNamespace(nsName),
		client.MatchingLabels{v1alpha1.ForgeLabel: name}); err != nil {
		return "", fmt.Errorf("list pods in %s: %w", nsName, err)
	}
	for _, pod := range pods.Items {
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.Name != "app" || !cs.Ready {
				continue
			}
			if i := strings.LastIndex(cs.ImageID, "@sha256:"); i >= 0 {
				return cs.ImageID[i+1:], nil
			}
		}
	}
	return "", nil
}

// DeploymentExists reports whether the named Deployment exists.
func (p *Provisioner) DeploymentExists(ctx context.Context, nsName, name string) (bool, error) {
	var d appsv1.Deployment
	err := p.client.Get(ctx, client.ObjectKey{Namespace: nsName, Name: name}, &d)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get deployment %s/%s: %w", nsName, name, err)
	}
	return true, nil
}
