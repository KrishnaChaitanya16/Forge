// Package v1alpha1 contains the Environment CRD, the shared contract between the
// operator, gateway, API server and webhook receiver.
// +kubebuilder:object:generate=true
// +groupName=forge.dev
package v1alpha1

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Environment is a per-PR preview environment.
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=env,categories=forge
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.lifecycleState`
// +kubebuilder:printcolumn:name="PR",type=integer,JSONPath=`.spec.pullRequest`
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.status.previewURL`
// +kubebuilder:printcolumn:name="Behind",type=integer,JSONPath=`.status.drift.commitsBehind`
// +kubebuilder:printcolumn:name="Stale",type=boolean,JSONPath=`.status.drift.stale`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Environment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              EnvironmentSpec   `json:"spec"`
	Status            EnvironmentStatus `json:"status,omitempty"`
}

// EnvironmentSpec is the desired state of an Environment.
type EnvironmentSpec struct {
	// Repository is the sanitised repo slug, e.g. "payments" for "team-a/payments".
	// +kubebuilder:validation:MaxLength=52
	// +kubebuilder:validation:Pattern=`^[a-z0-9][a-z0-9-]*[a-z0-9]$`
	Repository string `json:"repository"`

	// PullRequest is the PR number.
	// +kubebuilder:validation:Minimum=1
	PullRequest int `json:"pullRequest"`

	// Owner is the GitHub login of the developer who opened the PR.
	// +kubebuilder:validation:MaxLength=39
	Owner string `json:"owner"`

	Image     ImageSpec       `json:"image"`
	Resources ResourceSpec    `json:"resources,omitempty"`
	Lifecycle LifecyclePolicy `json:"lifecycle,omitempty"`
	Drift     DriftPolicy     `json:"drift,omitempty"`
	// Storage is stateless only in the MVP.
	Storage StorageSpec `json:"storage,omitempty"`

	// BaseBranch is the branch the PR targets, e.g. "main". Drift detection is
	// skipped when empty.
	// +kubebuilder:validation:MaxLength=255
	BaseBranch string `json:"baseBranch,omitempty"`

	// BaseRepo is the full name of the repo owning the base branch, e.g. "team-a/payments".
	// +kubebuilder:validation:MaxLength=255
	BaseRepo string `json:"baseRepo,omitempty"`
}

// DriftPolicy configures the response to base-branch drift.
type DriftPolicy struct {
	// Policy: warn | auto-rebuild | block | off.
	// +kubebuilder:validation:Enum=warn;auto-rebuild;block;off
	// +kubebuilder:default="warn"
	Policy string `json:"policy,omitempty"`

	// CommitThreshold is how far the base may move ahead before the environment
	// is stale. 0 disables the commit-count trigger.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=10
	CommitThreshold int `json:"commitThreshold,omitempty"`

	// MaxAge is the branch-point age before the environment is stale.
	// +kubebuilder:validation:Pattern=`^[0-9]+h$`
	// +kubebuilder:default="72h"
	MaxAge string `json:"maxAge,omitempty"`
}

// ImageSpec identifies the application image.
type ImageSpec struct {
	// Repository is the registry path without tag, e.g. "payments-service".
	// +kubebuilder:validation:MaxLength=255
	Repository string `json:"repository"`
	// Tag is the mutable tag for this PR, e.g. "pr-101-abc123".
	Tag string `json:"tag"`
	// Port the container listens on.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +kubebuilder:default=8080
	Port int32 `json:"port,omitempty"`
}

// LifecyclePolicy controls hibernation, TTL and priority.
type LifecyclePolicy struct {
	// WarmHibernateAfter is the inactivity before warm hibernation.
	// +kubebuilder:validation:Pattern=`^[0-9]+(m|h)$`
	// +kubebuilder:default="15m"
	WarmHibernateAfter string `json:"warmHibernateAfter,omitempty"`

	// DeepHibernateAfter is the inactivity before deep hibernation.
	// +kubebuilder:validation:Pattern=`^[0-9]+(m|h)$`
	// +kubebuilder:default="2h"
	DeepHibernateAfter string `json:"deepHibernateAfter,omitempty"`

	// TTL is the maximum lifetime from acceptance. Hours only, e.g. "72h".
	// +kubebuilder:validation:Pattern=`^[0-9]+h$`
	// +kubebuilder:default="72h"
	TTL string `json:"ttl,omitempty"`

	// Priority: pinned | high | normal | low. Non-normal overrides the hibernate timers.
	// +kubebuilder:validation:Enum=pinned;high;normal;low
	// +kubebuilder:default="normal"
	Priority string `json:"priority,omitempty"`

	// PredictiveWake enables restoring from GitHub intent signals.
	// +kubebuilder:default=true
	PredictiveWake *bool `json:"predictiveWake,omitempty"`

	// PredictiveWakeTTL is how long a predictively-woken environment waits for traffic.
	// +kubebuilder:validation:Pattern=`^[0-9]+(m|h)$`
	// +kubebuilder:default="10m"
	PredictiveWakeTTL string `json:"predictiveWakeTTL,omitempty"`
}

// ResourceSpec sets per-environment resources.
type ResourceSpec struct {
	// +kubebuilder:validation:Pattern=`^[0-9]+(m|[0-9])$`
	// +kubebuilder:default="200m"
	CPURequest string `json:"cpuRequest,omitempty"`
	// +kubebuilder:validation:Pattern=`^[0-9]+(m|[0-9])$`
	// +kubebuilder:default="500m"
	CPULimit string `json:"cpuLimit,omitempty"`
	// +kubebuilder:validation:Pattern=`^[0-9]+(Mi|Gi)$`
	// +kubebuilder:default="256Mi"
	MemoryRequest string `json:"memoryRequest,omitempty"`
	// +kubebuilder:validation:Pattern=`^[0-9]+(Mi|Gi)$`
	// +kubebuilder:default="512Mi"
	MemoryLimit string `json:"memoryLimit,omitempty"`
}

// StorageSpec is reserved; the MVP is stateless.
type StorageSpec struct {
	Persistent bool `json:"persistent,omitempty"`
	// +kubebuilder:default="1Gi"
	SizeLimit string `json:"sizeLimit,omitempty"`
}

// EnvironmentStatus is written by the operator. The gateway may patch only
// lastActivityAt; the lifecycle manager only lifecycleState and message; the
// webhook receiver only drift and headSHA.
type EnvironmentStatus struct {
	// +kubebuilder:validation:Enum=PROVISIONING;ACTIVE;WARM_HIBERNATED;DEEP_HIBERNATED;RESTORING;TERMINATING;TERMINATED;PROVISIONING_FAILED;RESTORATION_FAILED
	LifecycleState LifecycleState `json:"lifecycleState,omitempty"`

	// PreviewURL is "<env.Name>.<domain>".
	PreviewURL string `json:"previewURL,omitempty"`

	// NamespaceName is the managed namespace, e.g. "forge-payments-pr-101".
	NamespaceName string `json:"namespaceName,omitempty"`

	// LastActivityAt is the last HTTP request, written (debounced) by the gateway.
	LastActivityAt *metav1.Time `json:"lastActivityAt,omitempty"`

	// ProvisioningStartedAt is set once, on entering PROVISIONING.
	ProvisioningStartedAt *metav1.Time `json:"provisioningStartedAt,omitempty"`

	// RestorationStartedAt is set each time RESTORING is entered.
	RestorationStartedAt *metav1.Time `json:"restorationStartedAt,omitempty"`

	// RestoredAt is when the environment last restored successfully.
	RestoredAt *metav1.Time `json:"restoredAt,omitempty"`

	// RestorationAttempts counts consecutive failed restorations.
	RestorationAttempts int `json:"restorationAttempts,omitempty"`

	// LastFailureReason is the last failure cause.
	LastFailureReason string `json:"lastFailureReason,omitempty"`

	// ActiveSince is when the environment first became ACTIVE.
	ActiveSince *metav1.Time `json:"activeSince,omitempty"`

	// ExpiresAt is computed from the TTL at acceptance.
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// ImageDigest is the immutable OCI digest (sha256:...). Not a git SHA.
	ImageDigest string `json:"imageDigest,omitempty"`

	// HeadSHA is the git head commit of the PR branch.
	// +kubebuilder:validation:MaxLength=40
	HeadSHA string `json:"headSHA,omitempty"`

	// RestorationTrigger is what triggered the current/last restoration.
	// +kubebuilder:validation:Enum=reactive;predictive
	RestorationTrigger string `json:"restorationTrigger,omitempty"`

	// HibernatedWorkloads is the inventory taken at hibernation time.
	// +kubebuilder:validation:MaxItems=20
	HibernatedWorkloads []HibernatedWorkload `json:"hibernatedWorkloads,omitempty"`

	// UnmanagedWorkloads lists workload kinds Forge does not hibernate.
	// +kubebuilder:validation:MaxItems=10
	UnmanagedWorkloads []string `json:"unmanagedWorkloads,omitempty"`

	// HibernationBlocked is set when hibernation was refused (too many workloads).
	HibernationBlocked bool `json:"hibernationBlocked,omitempty"`

	// Drift is the drift state relative to the base branch.
	Drift *DriftStatus `json:"drift,omitempty"`

	// Message is a human-readable status message.
	Message string `json:"message,omitempty"`

	// ObservedGeneration is the last generation the operator reconciled.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions is the standard condition list.
	// +kubebuilder:validation:MaxItems=5
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// HibernatedWorkload records one workload captured at hibernation time.
type HibernatedWorkload struct {
	// +kubebuilder:validation:Enum=Deployment;CronJob
	Kind string `json:"kind"`
	Name string `json:"name"`
	// OriginalReplicas is restored verbatim on wake. Ignored for CronJob.
	OriginalReplicas int32 `json:"originalReplicas"`
	// ForgeOwned means Forge created it and may delete and recreate it.
	ForgeOwned bool `json:"forgeOwned"`
	// HPAName is an HPA targeting this workload, captured and deleted at hibernation.
	HPAName string `json:"hpaName,omitempty"`
	// HPASpec is the serialised autoscaling/v2 HPA spec.
	HPASpec string `json:"hpaSpec,omitempty"`
}

// DriftStatus is the last drift evaluation.
type DriftStatus struct {
	BranchPoint    string       `json:"branchPoint,omitempty"`
	BaseHead       string       `json:"baseHead,omitempty"`
	CommitsBehind  int          `json:"commitsBehind,omitempty"`
	BranchPointAt  *metav1.Time `json:"branchPointAt,omitempty"`
	Stale          bool         `json:"stale,omitempty"`
	LastCheckedAt  *metav1.Time `json:"lastCheckedAt,omitempty"`
	LastCheckError string       `json:"lastCheckError,omitempty"`
	LastRebuildAt  *metav1.Time `json:"lastRebuildAt,omitempty"`
}

// GetLastRebuildAt is nil-receiver safe: Status.Drift is nil before the first check.
func (d *DriftStatus) GetLastRebuildAt() *metav1.Time {
	if d == nil {
		return nil
	}
	return d.LastRebuildAt
}

// LifecycleState is the state-machine position of an Environment.
type LifecycleState string

// Lifecycle states.
const (
	StateProvisioning       LifecycleState = "PROVISIONING"
	StateActive             LifecycleState = "ACTIVE"
	StateWarmHibernated     LifecycleState = "WARM_HIBERNATED"
	StateDeepHibernated     LifecycleState = "DEEP_HIBERNATED"
	StateRestoring          LifecycleState = "RESTORING"
	StateTerminating        LifecycleState = "TERMINATING"
	StateTerminated         LifecycleState = "TERMINATED"
	StateProvisioningFailed LifecycleState = "PROVISIONING_FAILED"
	StateRestorationFailed  LifecycleState = "RESTORATION_FAILED"
)

// Labels, finalizer and tunables shared across components.
const (
	ForgeFinalizer = "forge.dev/cleanup"
	ForgeLabel     = "forge.dev/environment"
	// ForgeOwnedLabel marks workloads Forge created; only these are deleted in deep hibernation.
	ForgeOwnedLabel = "forge.dev/owned"
	// ForgeManagedLabel marks namespaces Forge manages.
	ForgeManagedLabel = "forge.dev/managed"

	// GracePeriod is the minimum uptime after a restore. It must stay below the
	// smallest warm threshold (5m for low priority).
	GracePeriod = 2 * time.Minute

	// DriftRebuildCooldown is the minimum gap between two auto-rebuilds.
	DriftRebuildCooldown = 1 * time.Hour

	// MaxHibernatedWorkloads bounds the workloads hibernated per namespace.
	MaxHibernatedWorkloads = 20
)

// Restoration trigger values.
const (
	TriggerReactive   = "reactive"
	TriggerPredictive = "predictive"
)

// Priority values.
const (
	PriorityPinned = "pinned"
	PriorityHigh   = "high"
	PriorityNormal = "normal"
	PriorityLow    = "low"
)

// EnvironmentList is a list of Environments.
// +kubebuilder:object:root=true
type EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Environment `json:"items"`
}
