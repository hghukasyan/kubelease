/*
Copyright 2026 KubeLease Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// FinalizerName is added to EnvironmentLease objects so the controller can
	// clean up the managed environment before the object is removed.
	FinalizerName = "platform.kubelease.io/finalizer"

	// LabelManagedBy identifies resources managed by KubeLease.
	LabelManagedBy = "app.kubernetes.io/managed-by"
	// ManagedByValue is the value of LabelManagedBy.
	ManagedByValue = "kubelease"
	// LabelLease links a managed resource back to its EnvironmentLease name.
	LabelLease = "kubelease.io/lease"
	// AnnotationLeaseUID binds a managed Namespace to a specific EnvironmentLease UID.
	AnnotationLeaseUID = "kubelease.io/lease-uid"
	// AnnotationControlClusterID identifies the control plane that owns the lease.
	AnnotationControlClusterID = "kubelease.io/control-cluster-id"
	// AnnotationTargetIdentity is the remote cluster identity captured at provision time.
	AnnotationTargetIdentity = "kubelease.io/target-identity"
	// AnnotationForceCleanupAcknowledged allows operators to unblock a stuck finalizer
	// after confirming remote cleanup is impossible or intentionally abandoned.
	// Value must be exactly "true". This is deliberately awkward.
	AnnotationForceCleanupAcknowledged = "kubelease.io/force-cleanup-acknowledged"

	// AnnotationSuspendOptIn marks a Deployment as eligible for hibernation.
	// Value must be exactly "true". Unannotated workloads are never scaled.
	AnnotationSuspendOptIn = "kubelease.io/suspend"
	// AnnotationSuspendOptInValue is the required value of AnnotationSuspendOptIn.
	AnnotationSuspendOptInValue = "true"
)

// LeasePhase is a high-level lifecycle summary. Conditions are authoritative
// for machine-readable health.
// +kubebuilder:validation:Enum=Pending;Provisioning;Active;Expiring;Suspending;Suspended;Resuming;Cleaning;Expired;Failed
type LeasePhase string

const (
	LeasePhasePending      LeasePhase = "Pending"
	LeasePhaseProvisioning LeasePhase = "Provisioning"
	LeasePhaseActive       LeasePhase = "Active"
	LeasePhaseExpiring     LeasePhase = "Expiring"
	LeasePhaseSuspending   LeasePhase = "Suspending"
	LeasePhaseSuspended    LeasePhase = "Suspended"
	LeasePhaseResuming     LeasePhase = "Resuming"
	LeasePhaseCleaning     LeasePhase = "Cleaning"
	LeasePhaseExpired      LeasePhase = "Expired"
	LeasePhaseFailed       LeasePhase = "Failed"
)

// Condition types for EnvironmentLease.
const (
	ConditionReady              = "Ready"
	ConditionExpiring           = "Expiring"
	ConditionCleanup            = "Cleanup"
	ConditionDegraded           = "Degraded"
	ConditionTargetClusterReady = "TargetClusterReady"
	ConditionSuspended          = "Suspended"
	ConditionTemplateResolved   = "TemplateResolved"
	ConditionPolicyViolation    = "PolicyViolation"
)

// Condition reasons.
const (
	ReasonProvisioning                = "Provisioning"
	ReasonEnvironmentReady            = "EnvironmentReady"
	ReasonNamespaceCreationFailed     = "NamespaceCreationFailed"
	ReasonResourceQuotaCreationFailed = "ResourceQuotaCreationFailed"
	ReasonLimitRangeCreationFailed    = "LimitRangeCreationFailed"
	ReasonNetworkPolicyCreationFailed = "NetworkPolicyCreationFailed"
	ReasonInvalidConfiguration        = "InvalidConfiguration"
	ReasonPolicyViolation             = "PolicyViolation"
	ReasonPolicyNotFound              = "PolicyNotFound"
	ReasonLeaseExpired                = "LeaseExpired"
	ReasonLeaseExpiring               = "LeaseExpiring"
	ReasonCleanupInProgress           = "CleanupInProgress"
	ReasonCleanupComplete             = "CleanupComplete"
	ReasonCleanupFailed               = "CleanupFailed"
	ReasonRenewalRejected             = "RenewalRejected"
	ReasonNamespaceAdoptRefused       = "NamespaceAdoptRefused"
	ReasonNamespaceUIDMismatch        = "NamespaceUIDMismatch"
	ReasonTargetClusterUnavailable    = "TargetClusterUnavailable"
	ReasonTargetNotFound              = "TargetNotFound"
	ReasonTargetDisabled              = "TargetDisabled"
	ReasonRemoteCleanupBlocked        = "RemoteCleanupBlocked"
	ReasonNoMatchingCluster           = "NoMatchingCluster"
	ReasonPlacementPending            = "PlacementPending"
	ReasonOwnershipMismatch           = "OwnershipMismatch"
	ReasonTargetIdentityMismatch      = "TargetIdentityMismatch"
	ReasonSuspensionDisabled          = "SuspensionDisabled"
	ReasonSuspensionRequested         = "SuspensionRequested"
	ReasonSuspending                  = "Suspending"
	ReasonEnvironmentSuspended        = "EnvironmentSuspended"
	ReasonResuming                    = "Resuming"
	ReasonEnvironmentResumed          = "EnvironmentResumed"
	ReasonSuspensionBlocked           = "SuspensionBlocked"
	ReasonSuspensionFailed            = "SuspensionFailed"
	ReasonResumeFailed                = "ResumeFailed"
	ReasonSuspensionDrift             = "SuspensionDrift"
	ReasonWorkloadUIDMismatch         = "WorkloadUIDMismatch"
	ReasonWorkloadMissing             = "WorkloadMissing"
	ReasonNoEligibleWorkloads         = "NoEligibleWorkloads"
	ReasonIdleSuspend                 = "IdleSuspend"
	ReasonTemplateResolved            = "TemplateResolved"
	ReasonTemplateNotFound            = "TemplateNotFound"
	ReasonTemplateInvalid             = "TemplateInvalid"
	ReasonTemplateUIDMismatch         = "TemplateUIDMismatch"
	ReasonTemplateAccessDenied        = "TemplateAccessDenied"
	ReasonTemplateSnapshotTooLarge    = "TemplateSnapshotTooLarge"
	ReasonOverrideRejected            = "OverrideRejected"
	ReasonNoTemplate                  = "NoTemplate"
	ReasonCapacityExhausted           = "CapacityExhausted"
	ReasonCapacityStale               = "CapacityStale"
	ReasonReservationFailed           = "ReservationFailed"
	ReasonResumeCapacityInsufficient  = "ResumeCapacityInsufficient"
)

// CleanupMode controls finalizer behavior when remote cleanup cannot complete.
// +kubebuilder:validation:Enum=RequireRemoteCleanup;BestEffort
type CleanupMode string

const (
	// CleanupModeRequireRemoteCleanup keeps the finalizer until remote cleanup
	// succeeds. Prefer for correctness; may block forever if a cluster is gone.
	CleanupModeRequireRemoteCleanup CleanupMode = "RequireRemoteCleanup"
	// CleanupModeBestEffort removes the finalizer even if the remote cluster is
	// unreachable (may orphan remote Namespaces).
	CleanupModeBestEffort CleanupMode = "BestEffort"
)

// CleanupPolicy configures EnvironmentLease deletion / expiration cleanup.
type CleanupPolicy struct {
	// Mode defaults to RequireRemoteCleanup when unset.
	// +optional
	// +kubebuilder:default=RequireRemoteCleanup
	Mode CleanupMode `json:"mode,omitempty"`
}

// EffectiveCleanupMode returns the cleanup mode, defaulting to RequireRemoteCleanup.
func (s EnvironmentLeaseSpec) EffectiveCleanupMode() CleanupMode {
	if s.CleanupPolicy == nil || s.CleanupPolicy.Mode == "" {
		return CleanupModeRequireRemoteCleanup
	}
	return s.CleanupPolicy.Mode
}

// ClusterStatus identifies where the environment Namespace was provisioned.
type ClusterStatus struct {
	// Name is the ClusterTarget name, or "local" when clusterRef/placement
	// resolved to the control-plane cluster.
	// +optional
	Name string `json:"name,omitempty"`

	// TargetUID is the ClusterTarget UID at selection time (empty for local).
	// +optional
	TargetUID string `json:"targetUID,omitempty"`

	// RemoteIdentity is a stable remote cluster fingerprint (typically the
	// kube-system Namespace UID) captured when the environment was provisioned.
	// Cleanup refuses to proceed if the live target identity differs.
	// +optional
	RemoteIdentity string `json:"remoteIdentity,omitempty"`
}

// PlacementStrategy selects how eligible ClusterTargets are scored.
// Empty preserves the historical StableHash behavior.
// +kubebuilder:validation:Enum=StableHash;Balanced;LeastAllocated;Weighted;RegionPreferred
type PlacementStrategy string

const (
	// PlacementStrategyStableHash spreads leases by hashing lease UID among matches.
	PlacementStrategyStableHash PlacementStrategy = "StableHash"
	// PlacementStrategyBalanced prefers targets with the most remaining estimated headroom.
	PlacementStrategyBalanced PlacementStrategy = "Balanced"
	// PlacementStrategyLeastAllocated prefers the lowest estimated utilization.
	PlacementStrategyLeastAllocated PlacementStrategy = "LeastAllocated"
	// PlacementStrategyWeighted multiplies remaining headroom by ClusterTarget weight.
	PlacementStrategyWeighted PlacementStrategy = "Weighted"
	// PlacementStrategyRegionPreferred prefers a region, then remaining headroom.
	PlacementStrategyRegionPreferred PlacementStrategy = "RegionPreferred"
)

// PlacementSpec selects a ClusterTarget via label selectors.
// Mutually exclusive with clusterRef.
type PlacementSpec struct {
	// Selector matches ClusterTarget scheduling labels (prefer metadata.labels
	// with kubelease.io/* keys; spec.labels are also considered).
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`

	// Strategy scores eligible targets after hard constraints are applied.
	// When omitted, StableHash is used for backward compatibility.
	// +optional
	Strategy PlacementStrategy `json:"strategy,omitempty"`

	// PreferredRegion is used by RegionPreferred. Compared against
	// ClusterTarget labels kubelease.io/region or region.
	// +optional
	PreferredRegion string `json:"preferredRegion,omitempty"`
}

// ExpirationReason explains why a lease reached effective expiration.
// +kubebuilder:validation:Enum=TTLExpired;IdleTimeout;ManualExpiration;SourceClosed
type ExpirationReason string

const (
	// ExpirationReasonTTLExpired means the hard TTL (createdAt+ttl) elapsed.
	ExpirationReasonTTLExpired ExpirationReason = "TTLExpired"
	// ExpirationReasonIdleTimeout means lastActivityAt+idleTTL elapsed first.
	ExpirationReasonIdleTimeout ExpirationReason = "IdleTimeout"
	// ExpirationReasonManualExpiration means the lease was explicitly expired/deleted.
	ExpirationReasonManualExpiration ExpirationReason = "ManualExpiration"
	// ExpirationReasonSourceClosed means the upstream source (e.g. PR) closed.
	ExpirationReasonSourceClosed ExpirationReason = "SourceClosed"
)

// LocalObjectReference identifies a cluster-scoped policy by name.
type LocalObjectReference struct {
	// Name of the referent.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// OwnerSpec identifies the human or team that owns the lease.
type OwnerSpec struct {
	// Name is the individual owner of the environment.
	// +optional
	Name string `json:"name,omitempty"`

	// Team is the owning team.
	// +optional
	Team string `json:"team,omitempty"`
}

// NamespaceSpec describes how the managed Namespace should be created.
type NamespaceSpec struct {
	// GenerateName is a prefix used with Kubernetes generateName semantics when
	// Name is empty. Example: "preview-" yields names like "preview-r82jx".
	// +optional
	GenerateName string `json:"generateName,omitempty"`

	// Name, if set, creates a Namespace with this exact name. Takes precedence
	// over GenerateName. Must not be a protected system namespace.
	// +optional
	Name string `json:"name,omitempty"`

	// Labels are applied to the managed Namespace (in addition to KubeLease
	// management labels).
	// +optional
	Labels map[string]string `json:"labels,omitempty"`

	// Annotations are applied to the managed Namespace.
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
}

// QuotaSpec maps to a ResourceQuota hard limit set.
// Requests become requests.<resource>; Limits become limits.<resource>.
type QuotaSpec struct {
	// Requests are summed into ResourceQuota hard as requests.<resource>.
	// +optional
	Requests corev1.ResourceList `json:"requests,omitempty"`

	// Limits are summed into ResourceQuota hard as limits.<resource>.
	// +optional
	Limits corev1.ResourceList `json:"limits,omitempty"`
}

// LimitsSpec maps to a LimitRange for Container type.
type LimitsSpec struct {
	// Default are default limits applied to containers that omit limits.
	// +optional
	Default corev1.ResourceList `json:"default,omitempty"`

	// DefaultRequest are default requests applied to containers that omit requests.
	// +optional
	DefaultRequest corev1.ResourceList `json:"defaultRequest,omitempty"`

	// Max is the maximum amount of resources a container may request/limit.
	// +optional
	Max corev1.ResourceList `json:"max,omitempty"`

	// Min is the minimum amount of resources a container may request/limit.
	// +optional
	Min corev1.ResourceList `json:"min,omitempty"`
}

// NetworkPolicySpec configures NetworkPolicy provisioning for the environment.
type NetworkPolicySpec struct {
	// DefaultDeny, when true, creates a NetworkPolicy that denies all ingress
	// and egress traffic by default.
	// +optional
	DefaultDeny bool `json:"defaultDeny,omitempty"`
}

// EnvironmentLeaseSpec defines the desired state of EnvironmentLease.
//
// Renewal model: extend a lease by increasing Spec.TTL. The controller derives
// status.expiresAt = status.createdAt + effectiveTTL and clamps it to
// status.maximumExpiresAt (= createdAt + effectiveMaxTTL).
//
// When PolicyRef is set, omitted fields take policy defaults. Values that
// violate policy hard limits are rejected (not silently clamped).
//
// Cluster targeting precedence:
//  1. clusterRef → exact ClusterTarget
//  2. placement → deterministic selector against ClusterTargets
//  3. neither → local control-plane cluster
//
// clusterRef and placement are mutually exclusive.
// +kubebuilder:validation:XValidation:rule="!(has(self.clusterRef) && has(self.placement))",message="clusterRef and placement are mutually exclusive"
type EnvironmentLeaseSpec struct {
	// TemplateRef references a cluster-scoped EnvironmentTemplate.
	// When omitted, the lease behaves exactly as before templates existed.
	// When set, omitted lease fields inherit template defaults, then policy
	// constraints are applied. Resolution is snapshotted on status.
	// +optional
	TemplateRef *LocalObjectReference `json:"templateRef,omitempty"`

	// PolicyRef references a cluster-scoped EnvironmentLeasePolicy.
	// +optional
	PolicyRef *LocalObjectReference `json:"policyRef,omitempty"`

	// ClusterRef selects a ClusterTarget for remote provisioning.
	// When omitted (and placement is also omitted), the environment is created
	// on the local (control-plane) cluster.
	// Credentials are never stored on the lease; only the target name is referenced.
	// Mutually exclusive with Placement.
	// +optional
	ClusterRef *LocalObjectReference `json:"clusterRef,omitempty"`

	// Placement selects a ClusterTarget by label selector when ClusterRef is omitted.
	// Selection is persisted in status.cluster.name and remains sticky after
	// provisioning begins. Mutually exclusive with ClusterRef.
	// +optional
	Placement *PlacementSpec `json:"placement,omitempty"`

	// CleanupPolicy controls finalizer behavior when remote cleanup fails.
	// Default: RequireRemoteCleanup (do not drop the finalizer while the remote
	// cluster is unreachable). Use BestEffort only when operators accept orphans.
	// +optional
	CleanupPolicy *CleanupPolicy `json:"cleanupPolicy,omitempty"`

	// TTL is the requested lifetime from CreatedAt.
	// Optional when PolicyRef provides ttl.default; otherwise required.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`

	// MaxTTL is the absolute maximum lifetime from CreatedAt.
	// If unset, defaults to effective TTL (or policy maxTTL/ttl.maximum).
	// +optional
	MaxTTL *metav1.Duration `json:"maxTTL,omitempty"`

	// IdleTTL is the inactivity window before an idle environment may expire.
	// When set, effective expiration is min(hardExpiresAt, lastActivityAt+idleTTL).
	// Heartbeats (kubectl kubelease touch) update status.lastActivityAt.
	// Activity can never bypass the hard TTL / maxTTL.
	// +optional
	IdleTTL *metav1.Duration `json:"idleTTL,omitempty"`

	// Renewable controls whether Spec.TTL may be increased to extend the lease.
	// Defaults to true when omitted (unless policy forces otherwise).
	// +optional
	Renewable *bool `json:"renewable,omitempty"`

	// Warnings are durations before expiration at which LeaseExpiring events
	// should be emitted (e.g. "1h", "15m"). Must be unique and > 0.
	// +optional
	// +listType=set
	Warnings []metav1.Duration `json:"warnings,omitempty"`

	// Owner identifies who requested the environment.
	// +optional
	Owner OwnerSpec `json:"owner,omitempty"`

	// Namespace configures the managed Namespace.
	// Required for leases without templateRef. Templated leases may omit
	// namespace when the template supplies generateName or name.
	// +optional
	Namespace NamespaceSpec `json:"namespace,omitempty"`

	// Quota, if set, creates a ResourceQuota in the managed Namespace.
	// +optional
	Quota *QuotaSpec `json:"quota,omitempty"`

	// Limits, if set, creates a LimitRange in the managed Namespace.
	// +optional
	Limits *LimitsSpec `json:"limits,omitempty"`

	// NetworkPolicy configures NetworkPolicy resources for the environment.
	// +optional
	NetworkPolicy *NetworkPolicySpec `json:"networkPolicy,omitempty"`

	// Suspension is an opt-in hibernation policy. When omitted, the lease never
	// suspends and existing Active/Expiring behavior is unchanged.
	// +optional
	Suspension *SuspensionPolicy `json:"suspension,omitempty"`
}

// ResumeStrategy controls how a Suspended environment returns to Active.
// +kubebuilder:validation:Enum=Manual;OnActivity
type ResumeStrategy string

const (
	// ResumeStrategyManual requires an explicit resume (CLI or spec.desiredState=Active).
	ResumeStrategyManual ResumeStrategy = "Manual"
	// ResumeStrategyOnActivity resumes when lastActivityAt is refreshed (touch).
	ResumeStrategyOnActivity ResumeStrategy = "OnActivity"
)

// SuspensionDesiredState is the requested hibernation state.
// +kubebuilder:validation:Enum=Active;Suspended
type SuspensionDesiredState string

const (
	// SuspensionDesiredActive requests a running environment.
	SuspensionDesiredActive SuspensionDesiredState = "Active"
	// SuspensionDesiredSuspended requests hibernation.
	SuspensionDesiredSuspended SuspensionDesiredState = "Suspended"
)

// SuspensionPolicy configures opt-in hibernation for an EnvironmentLease.
// +kubebuilder:validation:XValidation:rule="!has(self.idleAfter) || duration(self.idleAfter) > duration('0s')",message="idleAfter must be greater than zero"
type SuspensionPolicy struct {
	// IdleAfter auto-suspends when lastActivityAt+idleAfter elapses.
	// Independent of idleTTL: idleAfter hibernates; idleTTL expires.
	// Must be greater than zero when set. Expiration still wins if idleTTL
	// elapses first.
	// +optional
	IdleAfter *metav1.Duration `json:"idleAfter,omitempty"`

	// ResumeStrategy defaults to Manual when unset.
	// +optional
	// +kubebuilder:default=Manual
	ResumeStrategy ResumeStrategy `json:"resumeStrategy,omitempty"`

	// DesiredState is the requested hibernation state. Defaults to Active.
	// kubectl kubelease suspend/resume patch this field.
	// +optional
	// +kubebuilder:default=Active
	DesiredState SuspensionDesiredState `json:"desiredState,omitempty"`

	// ResumeAt is set by kubectl kubelease resume. After an idle auto-suspend
	// (desiredState stays Active), resume proceeds only when resumeAt is later
	// than status.suspension.suspendedAt, unless resumeStrategy=OnActivity and
	// lastActivityAt is later than suspendedAt.
	// +optional
	ResumeAt *metav1.Time `json:"resumeAt,omitempty"`

	// WorkloadSelector optionally restricts eligible Deployments.
	// Eligibility always also requires annotation kubelease.io/suspend=true.
	// +optional
	WorkloadSelector *metav1.LabelSelector `json:"workloadSelector,omitempty"`
}

// SuspensionEnabled reports whether the lease opted into hibernation.
func (s EnvironmentLeaseSpec) SuspensionEnabled() bool {
	return s.Suspension != nil
}

// EffectiveResumeStrategy returns the resume strategy, defaulting to Manual.
func (p *SuspensionPolicy) EffectiveResumeStrategy() ResumeStrategy {
	if p == nil || p.ResumeStrategy == "" {
		return ResumeStrategyManual
	}
	return p.ResumeStrategy
}

// EffectiveDesiredState returns the desired hibernation state, defaulting to Active.
func (p *SuspensionPolicy) EffectiveDesiredState() SuspensionDesiredState {
	if p == nil || p.DesiredState == "" {
		return SuspensionDesiredActive
	}
	return p.DesiredState
}

// IdleAfterDuration returns idleAfter, or zero when unset.
func (p *SuspensionPolicy) IdleAfterDuration() time.Duration {
	if p == nil || p.IdleAfter == nil {
		return 0
	}
	return p.IdleAfter.Duration
}

// IsRenewable returns whether the lease may be extended. Default true.
// Prefer ResolvedConfig.Renewable after policy resolution.
func (s EnvironmentLeaseSpec) IsRenewable() bool {
	if s.Renewable == nil {
		return true
	}
	return *s.Renewable
}

// RequestedTTL returns the explicitly requested TTL, or zero if unset.
func (s EnvironmentLeaseSpec) RequestedTTL() time.Duration {
	if s.TTL == nil {
		return 0
	}
	return s.TTL.Duration
}

// EnvironmentLeaseStatus defines the observed state of EnvironmentLease.
type EnvironmentLeaseStatus struct {
	// Phase is a human-readable summary of the lease lifecycle.
	// Prefer Conditions for programmatic decisions.
	// +optional
	Phase LeasePhase `json:"phase,omitempty"`

	// Namespace is the name of the managed Namespace.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// NamespaceUID is the Kubernetes UID of the managed Namespace captured at
	// provision time. Cleanup and adoption refuse to proceed if the live
	// Namespace UID differs (same name, recreated object).
	// +optional
	NamespaceUID string `json:"namespaceUID,omitempty"`

	// Cluster identifies the target cluster hosting the Namespace.
	// +optional
	Cluster *ClusterStatus `json:"cluster,omitempty"`

	// CreatedAt is when the lease window started. Initialized once from
	// metadata.creationTimestamp and never reset on controller restart.
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`

	// ExpiresAt is the hard expiration: CreatedAt + Spec.TTL, <= MaximumExpiresAt.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// MaximumExpiresAt is CreatedAt + effective MaxTTL. Renewals cannot exceed this.
	// +optional
	MaximumExpiresAt *metav1.Time `json:"maximumExpiresAt,omitempty"`

	// LastActivityAt is the last observed heartbeat. Initialized to CreatedAt and
	// updated by explicit activity (kubectl kubelease touch). Lives in status
	// because it is observed runtime state, not desired configuration.
	// +optional
	LastActivityAt *metav1.Time `json:"lastActivityAt,omitempty"`

	// IdleExpiresAt is LastActivityAt + effective idleTTL when idleTTL is set.
	// Capped so it never exceeds ExpiresAt / MaximumExpiresAt.
	// +optional
	IdleExpiresAt *metav1.Time `json:"idleExpiresAt,omitempty"`

	// EffectiveExpiresAt is min(ExpiresAt, IdleExpiresAt) when idle is enabled,
	// otherwise equal to ExpiresAt. Controllers schedule and expire against this.
	// +optional
	EffectiveExpiresAt *metav1.Time `json:"effectiveExpiresAt,omitempty"`

	// ExpirationReason is set when the lease has effectively expired.
	// +optional
	ExpirationReason ExpirationReason `json:"expirationReason,omitempty"`

	// WarningsDelivered lists warning durations (canonical strings like "1h")
	// for which a LeaseExpiring event has already been emitted.
	// +optional
	// +listType=set
	WarningsDelivered []string `json:"warningsDelivered,omitempty"`

	// Effective holds the policy-resolved values used for reconciliation.
	// +optional
	Effective *EffectiveLeaseSpec `json:"effective,omitempty"`

	// ObservedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions represent the latest available observations of the lease.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Suspension is observed hibernation state. Nil when the lease has never
	// entered Suspending and has no retained replica snapshot.
	// +optional
	Suspension *SuspensionStatus `json:"suspension,omitempty"`

	// ResolvedTemplate is the immutable template resolution snapshot.
	// Nil when the lease has no templateRef.
	// +optional
	ResolvedTemplate *ResolvedTemplateStatus `json:"resolvedTemplate,omitempty"`

	// Placement records the last placement decision for explainability.
	// +optional
	Placement *PlacementDecisionStatus `json:"placement,omitempty"`

	// Reservation records the capacity reservation held for this lease.
	// +optional
	Reservation *ReservationStatus `json:"reservation,omitempty"`
}

// PlacementCandidateStatus is one scored or rejected cluster in a placement report.
type PlacementCandidateStatus struct {
	// Name is the ClusterTarget name or "local".
	Name string `json:"name"`

	// Score is the strategy score. Higher is better. Zero when rejected.
	// +optional
	Score int64 `json:"score,omitempty"`

	// Rejected is true when a hard constraint excluded this cluster.
	// +optional
	Rejected bool `json:"rejected,omitempty"`

	// Reason explains rejection or scoring context.
	// +optional
	Reason string `json:"reason,omitempty"`
}

// PlacementDecisionStatus is a bounded explainability snapshot.
type PlacementDecisionStatus struct {
	// Strategy is the scoring strategy used.
	// +optional
	Strategy PlacementStrategy `json:"strategy,omitempty"`

	// Selected is the chosen cluster name.
	// +optional
	Selected string `json:"selected,omitempty"`

	// Reason explains the selection or pending outcome.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Candidates lists accepted clusters with scores (bounded).
	// +optional
	Candidates []PlacementCandidateStatus `json:"candidates,omitempty"`

	// Rejected lists clusters excluded by hard constraints (bounded).
	// +optional
	Rejected []PlacementCandidateStatus `json:"rejected,omitempty"`
}

// ReservationStatus is the lease-side view of a ClusterCapacityLedger entry.
type ReservationStatus struct {
	// Cluster is the cluster holding the reservation.
	// +optional
	Cluster string `json:"cluster,omitempty"`

	// Phase is Reserved, Committed, or Suspended.
	// +optional
	Phase string `json:"phase,omitempty"`

	// CPU is the reserved CPU request estimate.
	// +optional
	CPU string `json:"cpu,omitempty"`

	// Memory is the reserved memory request estimate.
	// +optional
	Memory string `json:"memory,omitempty"`
}

// SuspendedWorkload records one opted-in Deployment captured before scale-down.
type SuspendedWorkload struct {
	// Name is the Deployment name in the managed Namespace.
	Name string `json:"name"`

	// UID is the Deployment UID at snapshot time. Resume refuses to scale a
	// replacement object that reused the same name.
	UID string `json:"uid"`

	// Replicas is the original spec.replicas value (defaulting nil to 1).
	Replicas int32 `json:"replicas"`

	// CPURequest is the estimated CPU request released by scaling this
	// Deployment to zero (quantity string, e.g. "250m"). Not a cost figure.
	// +optional
	CPURequest string `json:"cpuRequest,omitempty"`

	// MemoryRequest is the estimated memory request released (e.g. "512Mi").
	// +optional
	MemoryRequest string `json:"memoryRequest,omitempty"`
}

// SuspensionTrigger records why the environment was suspended.
// +kubebuilder:validation:Enum=DesiredState;IdleAfter
type SuspensionTrigger string

const (
	// SuspensionTriggerDesiredState means spec.suspension.desiredState=Suspended.
	SuspensionTriggerDesiredState SuspensionTrigger = "DesiredState"
	// SuspensionTriggerIdleAfter means lastActivityAt+idleAfter elapsed.
	SuspensionTriggerIdleAfter SuspensionTrigger = "IdleAfter"
)

// SuspensionStatus is durable hibernation progress used for crash recovery.
type SuspensionStatus struct {
	// StartedAt is when the current suspend or resume operation began.
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`

	// SuspendedAt is when the environment reached Suspended.
	// +optional
	SuspendedAt *metav1.Time `json:"suspendedAt,omitempty"`

	// Trigger records whether hibernation was explicit or idle-driven.
	// +optional
	Trigger SuspensionTrigger `json:"trigger,omitempty"`

	// Workloads is the replica snapshot persisted before any scale-down.
	// +optional
	// +listType=map
	// +listMapKey=name
	Workloads []SuspendedWorkload `json:"workloads,omitempty"`

	// EstimatedReleasedCPU is the sum of snapshotted CPU requests.
	// This is a Kubernetes request estimate, not financial savings.
	// +optional
	EstimatedReleasedCPU string `json:"estimatedReleasedCPU,omitempty"`

	// EstimatedReleasedMemory is the sum of snapshotted memory requests.
	// +optional
	EstimatedReleasedMemory string `json:"estimatedReleasedMemory,omitempty"`

	// Message explains a block, drift, or partial recovery.
	// +optional
	Message string `json:"message,omitempty"`
}

// EffectiveLeaseSpec records the resolved lease parameters after policy application.
type EffectiveLeaseSpec struct {
	// PolicyName is the referenced policy, if any.
	// +optional
	PolicyName string `json:"policyName,omitempty"`

	// TTL is the effective lease TTL.
	TTL metav1.Duration `json:"ttl"`

	// MaxTTL is the effective maximum lifetime.
	MaxTTL metav1.Duration `json:"maxTTL"`

	// IdleTTL is the effective idle TTL when configured.
	// +optional
	IdleTTL *metav1.Duration `json:"idleTTL,omitempty"`

	// Renewable is the effective renewability.
	Renewable bool `json:"renewable"`

	// DefaultDeny is whether default-deny NetworkPolicy is effective.
	DefaultDeny bool `json:"defaultDeny"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=envlease;el
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.status.cluster.name`
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespace`
// +kubebuilder:printcolumn:name="Expires",type=date,JSONPath=`.status.effectiveExpiresAt`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.expirationReason`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// EnvironmentLease is the Schema for the environmentleases API.
// It is cluster-scoped because it manages Namespaces (cluster-scoped) and
// supporting resources inside those namespaces.
type EnvironmentLease struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EnvironmentLeaseSpec   `json:"spec,omitempty"`
	Status EnvironmentLeaseStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// EnvironmentLeaseList contains a list of EnvironmentLease.
type EnvironmentLeaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EnvironmentLease `json:"items"`
}

func init() {
	SchemeBuilder.Register(&EnvironmentLease{}, &EnvironmentLeaseList{})
}
