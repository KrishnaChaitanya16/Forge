package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// +groupName=forge.dev

// LifecycleState is the state of an Environment.
type LifecycleState string

const (
	StateProvisioning      LifecycleState = "PROVISIONING"
	StateActive            LifecycleState = "ACTIVE"
	StateWarmHibernated    LifecycleState = "WARM_HIBERNATED"
	StateDeepHibernated    LifecycleState = "DEEP_HIBERNATED"
	StateRestoring         LifecycleState = "RESTORING"
	StateRestorationFailed LifecycleState = "RESTORATION_FAILED"
	StateTerminating       LifecycleState = "TERMINATING"
	StateTerminated        LifecycleState = "TERMINATED"
	StateProvisioningFailed LifecycleState = "PROVISIONING_FAILED"
)

// RestorationTrigger distinguishes predictive from reactive wakes.
type RestorationTrigger string

const (
	TriggerReactive   RestorationTrigger = "reactive"
	TriggerPredictive RestorationTrigger = "predictive"
)

// Priority controls hibernation and eviction order.
type Priority string

const (
	PriorityPinned Priority = "pinned"
	PriorityHigh   Priority = "high"
	PriorityNormal Priority = "normal"
	PriorityLow    Priority = "low"
)

// DriftPolicy controls how Forge responds to base-branch drift.
type DriftPolicy string

const (
	DriftPolicyWarn        DriftPolicy = "warn"
	DriftPolicyAutoRebuild DriftPolicy = "auto-rebuild"
	DriftPolicyBlock       DriftPolicy = "block"
	DriftPolicyOff         DriftPolicy = "off"
)

const (
	ForgeOwnedLabel          = "forge.dev/owned"
	EnvironmentLabel         = "forge.dev/environment"
	MaxHibernatedWorkloads   = 20
	ForgeGroup               = "forge.dev"
	ForgeVersion             = "v1alpha1"
	EnvironmentKind          = "Environment"
	EnvironmentResource      = "environments"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=env
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.lifecycleState`
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespaceName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Environment is the Schema for the environments API.
type Environment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EnvironmentSpec   `json:"spec,omitempty"`
	Status EnvironmentStatus `json:"status,omitempty"`
}

// EnvironmentSpec defines the desired state of Environment.
type EnvironmentSpec struct {
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=253
	Image string `json:"image"`

	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=253
	RepoURL string `json:"repoURL"`

	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=253
	PRBranch string `json:"prBranch"`

	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Maximum=99999
	// +kubebuilder:validation:Minimum=1
	PRNumber int `json:"prNumber"`

	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=253
	BaseRef string `json:"baseRef"`

	// +kubebuilder:default="72h"
	TTL string `json:"ttl,omitempty"`

	// +kubebuilder:default=8080
	Port int32 `json:"port,omitempty"`

	Lifecycle LifecyclePolicy `json:"lifecycle,omitempty"`
	Drift     DriftSpec       `json:"drift,omitempty"`
	Resources ResourceSpec    `json:"resources,omitempty"`
}

// LifecyclePolicy controls hibernation thresholds and priority.
type LifecyclePolicy struct {
	// +kubebuilder:validation:Enum=pinned;high;normal;low
	// +kubebuilder:default=normal
	Priority Priority `json:"priority,omitempty"`

	// +kubebuilder:default="15m"
	WarmAfter string `json:"warmAfter,omitempty"`

	// +kubebuilder:default="2h"
	DeepAfter string `json:"deepAfter,omitempty"`
}

// DriftSpec configures drift detection behaviour.
type DriftSpec struct {
	// +kubebuilder:validation:Enum=warn;auto-rebuild;block;off
	// +kubebuilder:default=warn
	Policy DriftPolicy `json:"policy,omitempty"`

	// +kubebuilder:default=10
	CommitThreshold int `json:"commitThreshold,omitempty"`
}

// ResourceSpec sets per-environment resource limits.
type ResourceSpec struct {
	// +kubebuilder:default="500m"
	CPULimit string `json:"cpuLimit,omitempty"`

	// +kubebuilder:default="512Mi"
	MemoryLimit string `json:"memoryLimit,omitempty"`

	// +kubebuilder:default="250m"
	CPURequest string `json:"cpuRequest,omitempty"`

	// +kubebuilder:default="256Mi"
	MemoryRequest string `json:"memoryRequest,omitempty"`
}

// EnvironmentStatus defines the observed state of Environment.
type EnvironmentStatus struct {
	LifecycleState LifecycleState `json:"lifecycleState,omitempty"`
	NamespaceName  string         `json:"namespaceName,omitempty"`
	PreviewURL     string         `json:"previewURL,omitempty"`

	// ImageDigest is the resolved OCI digest (sha256:...) of the running image.
	ImageDigest string `json:"imageDigest,omitempty"`

	// HeadSHA is the git commit SHA the environment was built from.
	HeadSHA string `json:"headSHA,omitempty"`

	ProvisioningStartedAt *metav1.Time `json:"provisioningStartedAt,omitempty"`
	ActiveSince           *metav1.Time `json:"activeSince,omitempty"`
	LastActivityAt        *metav1.Time `json:"lastActivityAt,omitempty"`
	ExpiresAt             *metav1.Time `json:"expiresAt,omitempty"`
	RestorationStartedAt  *metav1.Time `json:"restorationStartedAt,omitempty"`
	RestoredAt            *metav1.Time `json:"restoredAt,omitempty"`

	RestorationAttempts int                `json:"restorationAttempts,omitempty"`
	RestorationTrigger  RestorationTrigger `json:"restorationTrigger,omitempty"`

	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// HibernatedWorkloads is the inventory taken at hibernation time.
	// +kubebuilder:validation:MaxItems=20
	HibernatedWorkloads []HibernatedWorkload `json:"hibernatedWorkloads,omitempty"`

	// UnmanagedWorkloads lists workload names Forge did not scale (user-owned, non-Forge).
	UnmanagedWorkloads []string `json:"unmanagedWorkloads,omitempty"`

	// HibernationBlocked is set when the namespace has too many workloads to safely hibernate.
	HibernationBlocked bool `json:"hibernationBlocked,omitempty"`

	Drift DriftStatus `json:"drift,omitempty"`

	Message string `json:"message,omitempty"`
}

// HibernatedWorkload records one workload captured at hibernation time.
type HibernatedWorkload struct {
	// +kubebuilder:validation:Enum=Deployment;CronJob
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	OriginalReplicas int32  `json:"originalReplicas"`
	ForgeOwned       bool   `json:"forgeOwned"`
	// HPAName is the HPA that targeted this workload, if any.
	HPAName string `json:"hpaName,omitempty"`
	// HPASpec is the full HPA spec serialised to JSON, restored after wake.
	HPASpec string `json:"hpaSpec,omitempty"`
}

// DriftStatus holds the result of the last drift check.
type DriftStatus struct {
	BranchPoint    string       `json:"branchPoint,omitempty"`
	BaseHead       string       `json:"baseHead,omitempty"`
	CommitsBehind  int          `json:"commitsBehind,omitempty"`
	Stale          bool         `json:"stale,omitempty"`
	LastCheckedAt  *metav1.Time `json:"lastCheckedAt,omitempty"`
	LastCheckError string       `json:"lastCheckError,omitempty"`
	LastRebuildAt  *metav1.Time `json:"lastRebuildAt,omitempty"`
}

// +kubebuilder:object:root=true

// EnvironmentList contains a list of Environment.
type EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Environment `json:"items"`
}
