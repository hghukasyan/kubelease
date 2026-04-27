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

package capacity

import (
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// Snapshot is estimated cluster capacity. It is not a scheduler guarantee.
type Snapshot struct {
	AllocatableCPU    resource.Quantity
	AllocatableMemory resource.Quantity
	RequestedCPU      resource.Quantity
	RequestedMemory   resource.Quantity
	ObservedAt        time.Time
	Stale             bool
	Error             string
}

// Demand is the estimated reservation a lease needs.
type Demand struct {
	CPU    resource.Quantity
	Memory resource.Quantity
	Slots  int32
}

// Totals is occupancy derived from a ledger.
type Totals struct {
	Leases         int32
	PendingCPU     resource.Quantity
	PendingMemory  resource.Quantity
	ReservedCPU    resource.Quantity
	ReservedMemory resource.Quantity
}

// DemandFromLease estimates reservation size from quota requests, then limits.
func DemandFromLease(lease *platformv1alpha1.EnvironmentLease) Demand {
	d := Demand{Slots: 1}
	if lease == nil || lease.Spec.Quota == nil {
		return d
	}
	if cpu, ok := lease.Spec.Quota.Requests["cpu"]; ok {
		d.CPU = cpu.DeepCopy()
	} else if cpu, ok := lease.Spec.Quota.Limits["cpu"]; ok {
		d.CPU = cpu.DeepCopy()
	}
	if mem, ok := lease.Spec.Quota.Requests["memory"]; ok {
		d.Memory = mem.DeepCopy()
	} else if mem, ok := lease.Spec.Quota.Limits["memory"]; ok {
		d.Memory = mem.DeepCopy()
	}
	return d
}

// FromStatus copies persisted telemetry into a Snapshot.
func FromStatus(st *platformv1alpha1.ClusterCapacityStatus) Snapshot {
	var s Snapshot
	if st == nil {
		s.Stale = true
		return s
	}
	if st.AllocatableCPU != nil {
		s.AllocatableCPU = st.AllocatableCPU.DeepCopy()
	}
	if st.AllocatableMemory != nil {
		s.AllocatableMemory = st.AllocatableMemory.DeepCopy()
	}
	if st.RequestedCPU != nil {
		s.RequestedCPU = st.RequestedCPU.DeepCopy()
	}
	if st.RequestedMemory != nil {
		s.RequestedMemory = st.RequestedMemory.DeepCopy()
	}
	if st.ObservedAt != nil {
		s.ObservedAt = st.ObservedAt.Time
	}
	s.Stale = st.Stale
	s.Error = st.TelemetryError
	return s
}

// ApplyToStatus writes a snapshot onto ClusterCapacityStatus, preserving lease counts.
func ApplyToStatus(st *platformv1alpha1.ClusterCapacityStatus, snap Snapshot, now time.Time, staleAfter time.Duration) {
	if st == nil {
		return
	}
	cpu := snap.AllocatableCPU.DeepCopy()
	mem := snap.AllocatableMemory.DeepCopy()
	reqCPU := snap.RequestedCPU.DeepCopy()
	reqMem := snap.RequestedMemory.DeepCopy()
	st.AllocatableCPU = &cpu
	st.AllocatableMemory = &mem
	st.RequestedCPU = &reqCPU
	st.RequestedMemory = &reqMem
	if !snap.ObservedAt.IsZero() {
		t := metav1.NewTime(snap.ObservedAt)
		st.ObservedAt = &t
	}
	st.TelemetryError = snap.Error
	st.Stale = IsStale(snap, now, staleAfter)
	st.SchedulabilityGuaranteed = false
}

// IsStale reports whether telemetry is missing or older than staleAfter.
func IsStale(snap Snapshot, now time.Time, staleAfter time.Duration) bool {
	if snap.ObservedAt.IsZero() {
		return true
	}
	if staleAfter <= 0 {
		staleAfter = platformv1alpha1.DefaultCapacityStaleAfter
	}
	return now.Sub(snap.ObservedAt) > staleAfter
}

// RemainingCPU returns allocatable - requested - pending reservations.
func RemainingCPU(snap Snapshot, pending resource.Quantity) resource.Quantity {
	out := snap.AllocatableCPU.DeepCopy()
	out.Sub(snap.RequestedCPU)
	out.Sub(pending)
	return out
}

// RemainingMemory returns allocatable - requested - pending reservations.
func RemainingMemory(snap Snapshot, pending resource.Quantity) resource.Quantity {
	out := snap.AllocatableMemory.DeepCopy()
	out.Sub(snap.RequestedMemory)
	out.Sub(pending)
	return out
}

// Fits reports whether estimated remaining capacity can hold demand.
// Zero demand always fits. Missing allocatable is treated as unknown (fits).
func Fits(snap Snapshot, pendingCPU, pendingMem, demandCPU, demandMem resource.Quantity) bool {
	if demandCPU.IsZero() && demandMem.IsZero() {
		return true
	}
	if snap.AllocatableCPU.IsZero() && snap.AllocatableMemory.IsZero() {
		return true
	}
	remainCPU := RemainingCPU(snap, pendingCPU)
	remainMem := RemainingMemory(snap, pendingMem)
	if !demandCPU.IsZero() && remainCPU.Cmp(demandCPU) < 0 {
		return false
	}
	if !demandMem.IsZero() && remainMem.Cmp(demandMem) < 0 {
		return false
	}
	return true
}

func addQty(a, b resource.Quantity) resource.Quantity {
	out := a.DeepCopy()
	out.Add(b)
	return out
}
