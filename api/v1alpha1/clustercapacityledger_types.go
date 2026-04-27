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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ReservationPhaseReserved holds budget while an environment is provisioning.
	ReservationPhaseReserved = "Reserved"
	// ReservationPhaseCommitted means the Namespace exists and Pod requests may appear.
	ReservationPhaseCommitted = "Committed"
	// ReservationPhaseSuspended releases CPU/memory while keeping the lease slot.
	ReservationPhaseSuspended = "Suspended"

	// MaxPlacementReportEntries bounds status.placement candidate lists.
	MaxPlacementReportEntries = 32
)

// CapacityReservation is one durable environment budget hold.
type CapacityReservation struct {
	// LeaseName is the EnvironmentLease name.
	LeaseName string `json:"leaseName"`

	// LeaseUID binds the reservation to a specific lease identity.
	LeaseUID string `json:"leaseUID"`

	// CPU is the estimated CPU request reserved for this environment.
	// +optional
	CPU resource.Quantity `json:"cpu,omitempty"`

	// Memory is the estimated memory request reserved for this environment.
	// +optional
	Memory resource.Quantity `json:"memory,omitempty"`

	// Slots is the lease-budget occupancy. Always 1 while the reservation exists.
	// +optional
	Slots int32 `json:"slots,omitempty"`

	// Phase is Reserved, Committed, or Suspended.
	// +kubebuilder:validation:Enum=Reserved;Committed;Suspended
	Phase string `json:"phase"`

	// CreatedAt is when the reservation was first written.
	// +optional
	CreatedAt metav1.Time `json:"createdAt,omitempty"`
}

// ClusterCapacityLedgerSpec is controller-owned reservation state for one cluster.
// Updates use optimistic concurrency (resourceVersion) so concurrent lease
// reconciles cannot oversubscribe configured environment budgets.
type ClusterCapacityLedgerSpec struct {
	// ClusterName is "local" or a ClusterTarget name. Must match metadata.name.
	// +kubebuilder:validation:MinLength=1
	ClusterName string `json:"clusterName"`

	// Reservations is the durable set of held environment budgets.
	// +optional
	// +listType=map
	// +listMapKey=leaseUID
	Reservations []CapacityReservation `json:"reservations,omitempty"`
}

// ClusterCapacityLedgerStatus is observed reservation totals and local telemetry.
type ClusterCapacityLedgerStatus struct {
	// ReservedLeases is the number of reservation slots currently held.
	// +optional
	ReservedLeases int32 `json:"reservedLeases,omitempty"`

	// ReservedCPU is the sum of non-suspended reservation CPU.
	// +optional
	ReservedCPU *resource.Quantity `json:"reservedCPU,omitempty"`

	// ReservedMemory is the sum of non-suspended reservation memory.
	// +optional
	ReservedMemory *resource.Quantity `json:"reservedMemory,omitempty"`

	// Capacity is local-cluster telemetry when ClusterName is "local".
	// Remote targets publish telemetry on ClusterTarget.status.capacity.
	// +optional
	Capacity *ClusterCapacityStatus `json:"capacity,omitempty"`

	// ObservedGeneration is the most recent generation observed.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=cpledger;capledger
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterName`
// +kubebuilder:printcolumn:name="Leases",type=integer,JSONPath=`.status.reservedLeases`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ClusterCapacityLedger stores Kubernetes-native capacity reservations for one cluster.
//
// The object name equals spec.clusterName. Controllers recover reservations after
// restart by reading this object; orphaned entries are garbage-collected when the
// owning EnvironmentLease is gone or finished cleanup.
type ClusterCapacityLedger struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ClusterCapacityLedgerSpec   `json:"spec,omitempty"`
	Status ClusterCapacityLedgerStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ClusterCapacityLedgerList contains a list of ClusterCapacityLedger.
type ClusterCapacityLedgerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterCapacityLedger `json:"items"`
}

func init() {
	SchemeBuilder.Register(&ClusterCapacityLedger{}, &ClusterCapacityLedgerList{})
}
