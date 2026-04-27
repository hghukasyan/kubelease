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

package controller

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/metrics"
	"github.com/hghukasyan/kubelease/internal/placement"
)

func (r *EnvironmentLeaseReconciler) reserveForDecision(
	ctx context.Context,
	leaseObj *platformv1alpha1.EnvironmentLease,
	decision placement.Decision,
) (*ctrl.Result, error) {
	if decision.ClusterName == "" || decision.ClusterName == platformv1alpha1.LocalClusterName {
		return nil, nil
	}
	demand := capacity.DemandFromLease(leaseObj)
	budget, telemetry, enforceFit, err := r.budgetForCluster(ctx, decision.ClusterName, decision.Strategy)
	if err != nil {
		return nil, err
	}
	phase := platformv1alpha1.ReservationPhaseReserved
	if leaseObj.Status.Namespace != "" {
		phase = platformv1alpha1.ReservationPhaseCommitted
	}
	if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseSuspended {
		phase = platformv1alpha1.ReservationPhaseSuspended
	}
	err = capacity.Reserve(ctx, r.Client, capacity.ReserveRequest{
		ClusterName: decision.ClusterName,
		LeaseName:   leaseObj.Name,
		LeaseUID:    string(leaseObj.UID),
		Demand:      demand,
		Phase:       phase,
		Budget:      budget,
		Telemetry:   telemetry,
		Now:         r.now(),
		EnforceFit:  enforceFit,
	})
	if err != nil {
		if errors.Is(err, capacity.ErrBudgetExceeded) {
			metrics.PlacementFailuresTotal.Inc()
			msg := err.Error()
			lease.MarkPending(leaseObj, platformv1alpha1.ReasonCapacityExhausted, msg)
			leaseObj.Status.Placement = placement.StatusFromDecision(decision)
			leaseObj.Status.Placement.Reason = msg
			return &ctrl.Result{RequeueAfter: targetUnavailableAfter}, nil
		}
		return nil, fmt.Errorf("reserve capacity: %w", err)
	}
	leaseObj.Status.Reservation = &platformv1alpha1.ReservationStatus{
		Cluster: decision.ClusterName,
		Phase:   phase,
		CPU:     demand.CPU.String(),
		Memory:  demand.Memory.String(),
	}
	return nil, nil
}

func (r *EnvironmentLeaseReconciler) budgetForCluster(
	ctx context.Context,
	cluster string,
	strategy platformv1alpha1.PlacementStrategy,
) (capacity.Budget, capacity.Snapshot, bool, error) {
	var budget capacity.Budget
	var snap capacity.Snapshot
	target := &platformv1alpha1.ClusterTarget{}
	if err := r.Get(ctx, types.NamespacedName{Name: cluster}, target); err != nil {
		return budget, snap, false, err
	}
	budget.MaxActiveLeases = target.Spec.MaxActiveLeases
	if target.Spec.CapacityBudget != nil {
		budget.MaxCPU = target.Spec.CapacityBudget.MaxCPU
		budget.MaxMemory = target.Spec.CapacityBudget.MaxMemory
	}
	snap = capacity.FromStatus(target.Status.Capacity)
	enforce := strategy == platformv1alpha1.PlacementStrategyBalanced ||
		strategy == platformv1alpha1.PlacementStrategyLeastAllocated ||
		strategy == platformv1alpha1.PlacementStrategyWeighted ||
		strategy == platformv1alpha1.PlacementStrategyRegionPreferred ||
		target.Spec.CapacityBudget != nil
	return budget, snap, enforce, nil
}

func (r *EnvironmentLeaseReconciler) commitReservation(ctx context.Context, leaseObj *platformv1alpha1.EnvironmentLease) error {
	if leaseObj.Status.Cluster == nil || leaseObj.Status.Cluster.Name == "" ||
		leaseObj.Status.Cluster.Name == platformv1alpha1.LocalClusterName {
		return nil
	}
	demand := capacity.DemandFromLease(leaseObj)
	if err := capacity.SetPhase(ctx, r.Client, leaseObj.Status.Cluster.Name, string(leaseObj.UID),
		platformv1alpha1.ReservationPhaseCommitted, demand); err != nil {
		return err
	}
	if leaseObj.Status.Reservation != nil {
		leaseObj.Status.Reservation.Phase = platformv1alpha1.ReservationPhaseCommitted
	}
	return nil
}

func (r *EnvironmentLeaseReconciler) releaseReservation(ctx context.Context, leaseObj *platformv1alpha1.EnvironmentLease) error {
	cluster := ""
	if leaseObj.Status.Reservation != nil {
		cluster = leaseObj.Status.Reservation.Cluster
	}
	if cluster == "" && leaseObj.Status.Cluster != nil {
		cluster = leaseObj.Status.Cluster.Name
	}
	if cluster == "" || cluster == platformv1alpha1.LocalClusterName {
		return nil
	}
	if err := capacity.Release(ctx, r.Client, cluster, string(leaseObj.UID)); err != nil {
		return err
	}
	leaseObj.Status.Reservation = nil
	return nil
}

func (r *EnvironmentLeaseReconciler) suspendReservation(ctx context.Context, leaseObj *platformv1alpha1.EnvironmentLease) error {
	if leaseObj.Status.Cluster == nil || leaseObj.Status.Cluster.Name == platformv1alpha1.LocalClusterName {
		return nil
	}
	return capacity.SetPhase(ctx, r.Client, leaseObj.Status.Cluster.Name, string(leaseObj.UID),
		platformv1alpha1.ReservationPhaseSuspended, capacity.Demand{})
}

func (r *EnvironmentLeaseReconciler) revalidateResumeCapacity(
	ctx context.Context,
	leaseObj *platformv1alpha1.EnvironmentLease,
) error {
	if leaseObj.Status.Cluster == nil || leaseObj.Status.Cluster.Name == "" ||
		leaseObj.Status.Cluster.Name == platformv1alpha1.LocalClusterName {
		return nil
	}
	demand := resumeDemand(leaseObj)
	budget, telemetry, _, err := r.budgetForCluster(ctx, leaseObj.Status.Cluster.Name, platformv1alpha1.PlacementStrategyBalanced)
	if err != nil {
		return err
	}
	return capacity.Reserve(ctx, r.Client, capacity.ReserveRequest{
		ClusterName: leaseObj.Status.Cluster.Name,
		LeaseName:   leaseObj.Name,
		LeaseUID:    string(leaseObj.UID),
		Demand:      demand,
		Phase:       platformv1alpha1.ReservationPhaseCommitted,
		Budget:      budget,
		Telemetry:   telemetry,
		Now:         r.now(),
		EnforceFit:  true,
	})
}

func resumeDemand(leaseObj *platformv1alpha1.EnvironmentLease) capacity.Demand {
	d := capacity.DemandFromLease(leaseObj)
	if leaseObj.Status.Suspension == nil {
		return d
	}
	if leaseObj.Status.Suspension.EstimatedReleasedCPU != "" {
		if q, err := resource.ParseQuantity(leaseObj.Status.Suspension.EstimatedReleasedCPU); err == nil && !q.IsZero() {
			d.CPU = q
		}
	}
	if leaseObj.Status.Suspension.EstimatedReleasedMemory != "" {
		if q, err := resource.ParseQuantity(leaseObj.Status.Suspension.EstimatedReleasedMemory); err == nil && !q.IsZero() {
			d.Memory = q
		}
	}
	return d
}
