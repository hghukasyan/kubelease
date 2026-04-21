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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Template access modes. Restricted requires the lease to match Access.Selector.
// Access selectors are an additional gate; they are not proof of tenant identity.
const (
	TemplateAccessPublic     TemplateAccessMode = "Public"
	TemplateAccessRestricted TemplateAccessMode = "Restricted"
)

const (
	// MaxTemplateSnapshotBytes is the maximum serialized resolved snapshot size.
	MaxTemplateSnapshotBytes = 64 * 1024
	// MaxTemplateMapEntries caps labels or annotations copied from a template.
	MaxTemplateMapEntries = 64
)

// TemplateAccessMode controls who may instantiate a template.
// +kubebuilder:validation:Enum=Public;Restricted
type TemplateAccessMode string

// TemplateNetworkPolicySpec configures NetworkPolicy defaults on a template.
// DefaultDeny is a pointer so unset is distinct from an explicit false.
type TemplateNetworkPolicySpec struct {
	// DefaultDeny, when true, creates a default-deny NetworkPolicy.
	// +optional
	DefaultDeny *bool `json:"defaultDeny,omitempty"`
}

// TemplateAccess restricts which leases may reference this template.
// Kubernetes RBAC remains the identity boundary. Lease labels and spec.owner
// are not treated as authenticated tenant identity.
type TemplateAccess struct {
	// Mode defaults to Public when Access is set without Mode.
	// Restricted without a Selector fails closed.
	// +optional
	Mode TemplateAccessMode `json:"mode,omitempty"`

	// Selector matches EnvironmentLease metadata.labels when Mode=Restricted.
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}

// EnvironmentTemplateSpec is an approved, reusable environment blueprint.
// Templates never embed Secrets, executable commands, or arbitrary
// cluster-scoped resources.
// +kubebuilder:validation:XValidation:rule="!(has(self.clusterRef) && has(self.placement))",message="clusterRef and placement are mutually exclusive"
type EnvironmentTemplateSpec struct {
	// TTL is the default lifetime applied when a lease omits spec.ttl.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`

	// MaxTTL is the default and ceiling maximum lifetime for instantiating leases.
	// +optional
	MaxTTL *metav1.Duration `json:"maxTTL,omitempty"`

	// IdleTTL is the default idle expiration window.
	// +optional
	IdleTTL *metav1.Duration `json:"idleTTL,omitempty"`

	// Renewable is the default renewability. Pointer distinguishes unset from false.
	// +optional
	Renewable *bool `json:"renewable,omitempty"`

	// Warnings are default warning durations before expiration.
	// +optional
	// +listType=set
	Warnings []metav1.Duration `json:"warnings,omitempty"`

	// Suspension is the default opt-in hibernation policy.
	// Runtime desiredState / resumeAt remain on the lease.
	// +optional
	Suspension *SuspensionPolicy `json:"suspension,omitempty"`

	// Namespace is the default managed Namespace configuration.
	// +optional
	Namespace NamespaceSpec `json:"namespace,omitempty"`

	// Quota is the default ResourceQuota.
	// +optional
	Quota *QuotaSpec `json:"quota,omitempty"`

	// Limits is the default LimitRange.
	// +optional
	Limits *LimitsSpec `json:"limits,omitempty"`

	// NetworkPolicy is the default NetworkPolicy configuration.
	// +optional
	NetworkPolicy *TemplateNetworkPolicySpec `json:"networkPolicy,omitempty"`

	// Placement is the default ClusterTarget selector.
	// Mutually exclusive with ClusterRef.
	// +optional
	Placement *PlacementSpec `json:"placement,omitempty"`

	// ClusterRef pins instantiating leases to a ClusterTarget when the lease
	// omits cluster targeting. Mutually exclusive with Placement.
	// +optional
	ClusterRef *LocalObjectReference `json:"clusterRef,omitempty"`

	// PolicyRef is the default EnvironmentLeasePolicy.
	// A lease policyRef may override this only when policyRef is allowed.
	// +optional
	PolicyRef *LocalObjectReference `json:"policyRef,omitempty"`

	// CleanupPolicy is the default remote cleanup behavior.
	// +optional
	CleanupPolicy *CleanupPolicy `json:"cleanupPolicy,omitempty"`

	// AllowedOverrides lists lease fields that may override template defaults.
	// When omitted, the controller allows ttl, maxTTL, idleTTL, owner,
	// namespace.name, and namespace.generateName.
	// An empty list permits no overrides except lease identity fields.
	// +optional
	// +listType=set
	AllowedOverrides []string `json:"allowedOverrides,omitempty"`

	// Access optionally restricts which leases may instantiate this template.
	// +optional
	Access *TemplateAccess `json:"access,omitempty"`
}

// EnvironmentTemplateStatus is reserved for observed template state.
type EnvironmentTemplateStatus struct {
	// ObservedGeneration is the most recent generation observed.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=envtemplate;etmpl
// +kubebuilder:printcolumn:name="TTL",type=string,JSONPath=`.spec.ttl`
// +kubebuilder:printcolumn:name="MaxTTL",type=string,JSONPath=`.spec.maxTTL`
// +kubebuilder:printcolumn:name="Policy",type=string,JSONPath=`.spec.policyRef.name`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// EnvironmentTemplate is a cluster-scoped, platform-approved environment blueprint.
// Leases instantiate a template via spec.templateRef. Resolution snapshots the
// effective configuration so later template edits do not silently mutate a
// provisioned environment.
type EnvironmentTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EnvironmentTemplateSpec   `json:"spec,omitempty"`
	Status EnvironmentTemplateStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// EnvironmentTemplateList contains a list of EnvironmentTemplate.
type EnvironmentTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EnvironmentTemplate `json:"items"`
}

// ResolvedTemplateStatus is the immutable configuration snapshot captured at
// first successful template resolution. Subsequent reconciles reuse this
// snapshot even if the live template changes, is deleted, or is recreated.
type ResolvedTemplateStatus struct {
	// TemplateName is the referenced template name at resolution time.
	TemplateName string `json:"templateName"`

	// TemplateUID is the template UID at resolution time.
	TemplateUID string `json:"templateUID"`

	// TemplateGeneration is metadata.generation at resolution time.
	TemplateGeneration int64 `json:"templateGeneration"`

	// ConfigHash is a SHA-256 hex digest of the canonical resolved configuration.
	ConfigHash string `json:"configHash"`

	// ResolvedAt is when the snapshot was first persisted.
	ResolvedAt metav1.Time `json:"resolvedAt"`

	// PolicyName is the policy selected at resolution (lease override or template default).
	// Live policy constraints are still re-evaluated every reconcile.
	// +optional
	PolicyName string `json:"policyName,omitempty"`

	// Spec is the frozen resolved lease configuration used for provisioning.
	Spec EnvironmentLeaseSpec `json:"spec"`
}

func init() {
	SchemeBuilder.Register(&EnvironmentTemplate{}, &EnvironmentTemplateList{})
}
