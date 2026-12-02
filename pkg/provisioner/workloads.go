package provisioner

import (
	"context"
	"encoding/json"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
)

// Workload kinds Forge hibernates.
const (
	KindDeployment = "Deployment"
	KindCronJob    = "CronJob"
)

// InventoryWorkloads lists every workload in the namespace and classifies it.
// It returns the hibernatable set and the workloads Forge will not touch.
func (p *Provisioner) InventoryWorkloads(ctx context.Context, ns string) ([]v1alpha1.HibernatedWorkload, []string, error) {
	var out []v1alpha1.HibernatedWorkload
	var unmanaged []string

	var deps appsv1.DeploymentList
	if err := p.client.List(ctx, &deps, client.InNamespace(ns)); err != nil {
		return nil, nil, fmt.Errorf("list deployments in %s: %w", ns, err)
	}
	for _, d := range deps.Items {
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		// Already at zero: recording 0 would restore it to zero and it would never come back.
		if replicas == 0 {
			continue
		}
		out = append(out, v1alpha1.HibernatedWorkload{
			Kind:             KindDeployment,
			Name:             d.Name,
			OriginalReplicas: replicas,
			ForgeOwned:       d.Labels[v1alpha1.ForgeOwnedLabel] == "true",
		})
	}

	var crons batchv1.CronJobList
	if err := p.client.List(ctx, &crons, client.InNamespace(ns)); err != nil {
		return nil, nil, fmt.Errorf("list cronjobs in %s: %w", ns, err)
	}
	for _, c := range crons.Items {
		if c.Spec.Suspend != nil && *c.Spec.Suspend {
			continue // suspended by the user: stays suspended after restore
		}
		// OriginalReplicas=1 is a "was running" sentinel; CronJobs have no replicas.
		out = append(out, v1alpha1.HibernatedWorkload{Kind: KindCronJob, Name: c.Name, OriginalReplicas: 1})
	}

	var sts appsv1.StatefulSetList
	if err := p.client.List(ctx, &sts, client.InNamespace(ns)); err != nil {
		return nil, nil, fmt.Errorf("list statefulsets in %s: %w", ns, err)
	}
	for _, s := range sts.Items {
		unmanaged = append(unmanaged, "StatefulSet/"+s.Name)
	}
	var dss appsv1.DaemonSetList
	if err := p.client.List(ctx, &dss, client.InNamespace(ns)); err != nil {
		return nil, nil, fmt.Errorf("list daemonsets in %s: %w", ns, err)
	}
	for _, s := range dss.Items {
		unmanaged = append(unmanaged, "DaemonSet/"+s.Name)
	}
	if len(unmanaged) > 10 {
		unmanaged = unmanaged[:10] // status.unmanagedWorkloads is capped at 10
	}
	return out, unmanaged, nil
}

// ScaleWorkload sets a workload to the given replica count (CronJobs are
// suspended when replicas == 0 and resumed otherwise).
func (p *Provisioner) ScaleWorkload(ctx context.Context, ns string, w v1alpha1.HibernatedWorkload, replicas int32) error {
	switch w.Kind {
	case KindDeployment:
		var d appsv1.Deployment
		if err := p.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: w.Name}, &d); err != nil {
			// Deleted out from under us: nothing left to scale.
			return client.IgnoreNotFound(fmt.Errorf("get deployment %s/%s: %w", ns, w.Name, err))
		}
		if d.Spec.Replicas != nil && *d.Spec.Replicas == replicas {
			return nil // already at target: no write, no spurious watch event
		}
		patch := client.MergeFrom(d.DeepCopy())
		d.Spec.Replicas = &replicas
		if err := p.client.Patch(ctx, &d, patch); err != nil {
			return fmt.Errorf("scale deployment %s/%s: %w", ns, w.Name, err)
		}
		return nil
	case KindCronJob:
		return p.SuspendCronJob(ctx, ns, w.Name, replicas == 0)
	default:
		return fmt.Errorf("unsupported workload kind %q", w.Kind)
	}
}

// SuspendCronJob suspends or resumes a CronJob.
func (p *Provisioner) SuspendCronJob(ctx context.Context, ns, name string, suspend bool) error {
	var c batchv1.CronJob
	if err := p.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &c); err != nil {
		return client.IgnoreNotFound(fmt.Errorf("get cronjob %s/%s: %w", ns, name, err))
	}
	if c.Spec.Suspend != nil && *c.Spec.Suspend == suspend {
		return nil
	}
	patch := client.MergeFrom(c.DeepCopy())
	c.Spec.Suspend = &suspend
	if err := p.client.Patch(ctx, &c, patch); err != nil {
		return fmt.Errorf("suspend cronjob %s/%s: %w", ns, name, err)
	}
	return nil
}

// EnsureWorkload brings a Forge-owned workload back after hibernation. The
// primary Deployment (named env.Name) is rebuilt from spec through the same
// EnsureDeployment used at provisioning, so only one place knows the pod spec.
// Anything else is scaled back up.
func (p *Provisioner) EnsureWorkload(ctx context.Context, env *v1alpha1.Environment, ns string, w v1alpha1.HibernatedWorkload, replicas int32) error {
	if w.Kind == KindDeployment && w.Name == env.Name {
		return p.EnsureDeployment(ctx, env, ns, replicas)
	}
	return p.ScaleWorkload(ctx, ns, w, replicas)
}

// DeleteWorkload removes a Forge-owned workload during deep hibernation.
// CronJobs are suspended, never deleted: their schedule cannot be rebuilt from spec.
func (p *Provisioner) DeleteWorkload(ctx context.Context, ns string, w v1alpha1.HibernatedWorkload) error {
	switch w.Kind {
	case KindDeployment:
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: w.Name}}
		if err := client.IgnoreNotFound(p.client.Delete(ctx, d)); err != nil {
			return fmt.Errorf("delete deployment %s/%s: %w", ns, w.Name, err)
		}
		return nil
	case KindCronJob:
		return p.SuspendCronJob(ctx, ns, w.Name, true)
	default:
		return fmt.Errorf("unsupported workload kind %q", w.Kind)
	}
}

// AreWorkloadsReady reports whether every Deployment has reached its original
// replica count Ready, and names the ones that have not.
func (p *Provisioner) AreWorkloadsReady(ctx context.Context, ns string, ws []v1alpha1.HibernatedWorkload) (bool, []string, error) {
	var notReady []string
	for _, w := range ws {
		if w.Kind != KindDeployment {
			continue // a suspended CronJob has no readiness concept
		}
		var d appsv1.Deployment
		if err := p.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: w.Name}, &d); err != nil {
			if apierrors.IsNotFound(err) {
				notReady = append(notReady, w.Name+" (not created yet)")
				continue
			}
			return false, nil, fmt.Errorf("get deployment %s/%s: %w", ns, w.Name, err)
		}
		// ReadyReplicas, not Available/Replicas: a Running Pod that has not passed
		// readiness would 502 when the gateway forwards to it.
		if d.Status.ReadyReplicas < w.OriginalReplicas {
			notReady = append(notReady, fmt.Sprintf("%s (%d/%d ready)", w.Name, d.Status.ReadyReplicas, w.OriginalReplicas))
		}
	}
	return len(notReady) == 0, notReady, nil
}

// CaptureAndDeleteHPAs serialises any HPA targeting a hibernated workload into ws
// (HPAName/HPASpec), calls persist so the capture is durable, and only then deletes
// the HPA — a crash between delete and persist would lose the spec for good. An HPA
// left in place sees replicas=0 and scales the Deployment straight back up. Idempotent
// on requeue. persist may be nil.
func (p *Provisioner) CaptureAndDeleteHPAs(ctx context.Context, ns string, ws []v1alpha1.HibernatedWorkload,
	persist func(context.Context) error) error {

	var hpas autoscalingv2.HorizontalPodAutoscalerList
	if err := p.client.List(ctx, &hpas, client.InNamespace(ns)); err != nil {
		return fmt.Errorf("list hpas in %s: %w", ns, err)
	}
	var matched []*autoscalingv2.HorizontalPodAutoscaler
	captured := false
	for i := range ws {
		for j := range hpas.Items {
			h := &hpas.Items[j]
			if h.Spec.ScaleTargetRef.Kind != ws[i].Kind || h.Spec.ScaleTargetRef.Name != ws[i].Name {
				continue
			}
			matched = append(matched, h)
			if ws[i].HPASpec != "" {
				continue // already captured on an earlier pass
			}
			raw, err := json.Marshal(h.Spec)
			if err != nil {
				return fmt.Errorf("marshal hpa %s/%s: %w", ns, h.Name, err)
			}
			ws[i].HPAName = h.Name
			ws[i].HPASpec = string(raw)
			captured = true
		}
	}
	if captured && persist != nil {
		if err := persist(ctx); err != nil {
			return fmt.Errorf("persist captured hpas: %w", err)
		}
	}
	for _, h := range matched {
		if err := client.IgnoreNotFound(p.client.Delete(ctx, h)); err != nil {
			return fmt.Errorf("delete hpa %s/%s: %w", ns, h.Name, err)
		}
	}
	return nil
}

// RestoreHPAs recreates captured HPAs. Call only after the workloads exist: an HPA
// with a dangling scaleTargetRef makes the HPA controller back off.
func (p *Provisioner) RestoreHPAs(ctx context.Context, ns string, ws []v1alpha1.HibernatedWorkload) error {
	for _, w := range ws {
		if w.HPAName == "" || w.HPASpec == "" {
			continue
		}
		var spec autoscalingv2.HorizontalPodAutoscalerSpec
		if err := json.Unmarshal([]byte(w.HPASpec), &spec); err != nil {
			return fmt.Errorf("unmarshal hpa spec for %s: %w", w.Name, err)
		}
		h := &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: w.HPAName, Namespace: ns}}
		if _, err := controllerutil.CreateOrUpdate(ctx, p.client, h, func() error {
			h.Spec = spec
			return nil
		}); err != nil {
			return fmt.Errorf("restore hpa %s/%s: %w", ns, w.HPAName, err)
		}
	}
	return nil
}
