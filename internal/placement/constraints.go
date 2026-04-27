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

package placement

import (
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
)

// Rejection is a hard-constraint failure for one cluster.
type Rejection struct {
	Name   string
	Reason string
}

type clusterView struct {
	Target   *platformv1alpha1.ClusterTarget
	Snapshot capacity.Snapshot
	Totals   capacity.Totals
	Active   int32
}

func capacityAware(strategy platformv1alpha1.PlacementStrategy) bool {
	switch strategy {
	case platformv1alpha1.PlacementStrategyBalanced,
		platformv1alpha1.PlacementStrategyLeastAllocated,
		platformv1alpha1.PlacementStrategyWeighted,
		platformv1alpha1.PlacementStrategyRegionPreferred:
		return true
	default:
		return false
	}
}

func resolveStrategy(lease *platformv1alpha1.EnvironmentLease, policy *platformv1alpha1.EnvironmentLeasePolicy) platformv1alpha1.PlacementStrategy {
	if lease != nil && lease.Spec.Placement != nil && lease.Spec.Placement.Strategy != "" {
		return lease.Spec.Placement.Strategy
	}
	if policy != nil && policy.Spec.Placement != nil && policy.Spec.Placement.Strategy != "" {
		return policy.Spec.Placement.Strategy
	}
	return platformv1alpha1.PlacementStrategyStableHash
}

func preferredRegion(lease *platformv1alpha1.EnvironmentLease, policy *platformv1alpha1.EnvironmentLeasePolicy) string {
	if lease != nil && lease.Spec.Placement != nil && lease.Spec.Placement.PreferredRegion != "" {
		return lease.Spec.Placement.PreferredRegion
	}
	if policy != nil && policy.Spec.Placement != nil && policy.Spec.Placement.PreferredRegion != "" {
		return policy.Spec.Placement.PreferredRegion
	}
	return ""
}

func evaluateConstraints(
	view clusterView,
	leaseSel, policySel labels.Selector,
	demand capacity.Demand,
	strategy platformv1alpha1.PlacementStrategy,
	now time.Time,
	counts map[string]int32,
) string {
	t := view.Target
	if t == nil {
		return "missing ClusterTarget"
	}
	if !t.DeletionTimestamp.IsZero() {
		return "ClusterTarget is deleting"
	}
	if !t.Spec.IsEnabled() {
		return "ClusterTarget is disabled"
	}
	if !targetHealthyEnabled(t) {
		return "ClusterTarget is not Ready"
	}
	if leaseSel != nil && !leaseSel.Matches(labels.Set(t.SchedulingLabels())) {
		return "does not match lease placement selector"
	}
	if policySel != nil && !policySel.Matches(labels.Set(t.SchedulingLabels())) {
		return "does not match policy placement selector"
	}
	if !underSoftCapacity(t, counts) {
		return "environment budget exhausted"
	}
	if t.Spec.MaxActiveLeases != nil && view.Totals.Leases >= *t.Spec.MaxActiveLeases {
		return fmt.Sprintf("reserved lease slots %d/%d", view.Totals.Leases, *t.Spec.MaxActiveLeases)
	}

	aware := capacityAware(strategy)
	staleAfter := t.Spec.StaleAfter()
	stale := view.Snapshot.Stale || capacity.IsStale(view.Snapshot, now, staleAfter)
	if aware && stale {
		return "capacity telemetry is stale"
	}

	if t.Spec.CapacityBudget != nil {
		if t.Spec.CapacityBudget.MaxCPU != nil {
			next := view.Totals.ReservedCPU.DeepCopy()
			next.Add(demand.CPU)
			if next.Cmp(*t.Spec.CapacityBudget.MaxCPU) > 0 {
				return "CPU capacity budget exceeded"
			}
		}
		if t.Spec.CapacityBudget.MaxMemory != nil {
			next := view.Totals.ReservedMemory.DeepCopy()
			next.Add(demand.Memory)
			if next.Cmp(*t.Spec.CapacityBudget.MaxMemory) > 0 {
				return "memory capacity budget exceeded"
			}
		}
	}

	if (aware || (!demand.CPU.IsZero() || !demand.Memory.IsZero())) && !stale {
		if !capacity.Fits(view.Snapshot, view.Totals.PendingCPU, view.Totals.PendingMemory, demand.CPU, demand.Memory) {
			return "estimated remaining CPU/memory insufficient"
		}
	}
	return ""
}

func utilization(view clusterView) float64 {
	cpu := ratio(view.Snapshot.RequestedCPU, view.Snapshot.AllocatableCPU)
	mem := ratio(view.Snapshot.RequestedMemory, view.Snapshot.AllocatableMemory)
	lease := 0.0
	if view.Target != nil && view.Target.Spec.MaxActiveLeases != nil && *view.Target.Spec.MaxActiveLeases > 0 {
		lease = float64(view.Active) / float64(*view.Target.Spec.MaxActiveLeases)
	}
	u := cpu
	if mem > u {
		u = mem
	}
	if lease > u {
		u = lease
	}
	return u
}

func ratio(used, total resource.Quantity) float64 {
	if total.IsZero() {
		return 0
	}
	return float64(used.MilliValue()) / float64(total.MilliValue())
}

func headroomScore(view clusterView) int64 {
	u := utilization(view)
	if u < 0 {
		u = 0
	}
	if u > 1 {
		u = 1
	}
	return int64((1 - u) * 1000)
}
