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
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// Budget is the hard reservation ceiling for one cluster.
type Budget struct {
	MaxActiveLeases *int32
	MaxCPU          *resource.Quantity
	MaxMemory       *resource.Quantity
}

// ReserveRequest is one optimistic reservation attempt.
type ReserveRequest struct {
	ClusterName string
	LeaseName   string
	LeaseUID    string
	Demand      Demand
	Phase       string
	Budget      Budget
	Telemetry   Snapshot
	Now         time.Time
	// EnforceFit rejects the reservation when estimated remaining resources
	// cannot hold Demand. Unknown telemetry does not reject.
	EnforceFit bool
}

// ErrBudgetExceeded is returned when a reservation would exceed configured budgets.
var ErrBudgetExceeded = fmt.Errorf("capacity budget exceeded")

// LedgerName returns the ClusterCapacityLedger object name for a cluster.
func LedgerName(cluster string) string {
	if cluster == "" {
		return platformv1alpha1.LocalClusterName
	}
	return cluster
}

// Reserve writes or refreshes a reservation using optimistic concurrency.
func Reserve(ctx context.Context, c client.Client, req ReserveRequest) error {
	if req.LeaseUID == "" || req.LeaseName == "" {
		return fmt.Errorf("reservation requires lease name and uid")
	}
	if req.Phase == "" {
		req.Phase = platformv1alpha1.ReservationPhaseReserved
	}
	if req.Now.IsZero() {
		req.Now = time.Now().UTC()
	}
	name := LedgerName(req.ClusterName)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		ledger, err := getOrCreateLedger(ctx, c, name)
		if err != nil {
			return err
		}
		if err := applyReservation(ledger, req); err != nil {
			return err
		}
		return c.Update(ctx, ledger)
	})
}

// Release removes a lease reservation. Missing ledgers or entries are ignored.
func Release(ctx context.Context, c client.Client, cluster, leaseUID string) error {
	if leaseUID == "" {
		return nil
	}
	name := LedgerName(cluster)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		ledger := &platformv1alpha1.ClusterCapacityLedger{}
		if err := c.Get(ctx, types.NamespacedName{Name: name}, ledger); err != nil {
			return client.IgnoreNotFound(err)
		}
		kept := ledger.Spec.Reservations[:0]
		changed := false
		for _, r := range ledger.Spec.Reservations {
			if r.LeaseUID == leaseUID {
				changed = true
				continue
			}
			kept = append(kept, r)
		}
		if !changed {
			return nil
		}
		ledger.Spec.Reservations = kept
		return c.Update(ctx, ledger)
	})
}

// SetPhase updates an existing reservation phase and optionally zeros resources.
func SetPhase(ctx context.Context, c client.Client, cluster, leaseUID, phase string, demand Demand) error {
	name := LedgerName(cluster)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		ledger := &platformv1alpha1.ClusterCapacityLedger{}
		if err := c.Get(ctx, types.NamespacedName{Name: name}, ledger); err != nil {
			return client.IgnoreNotFound(err)
		}
		found := false
		for i := range ledger.Spec.Reservations {
			if ledger.Spec.Reservations[i].LeaseUID != leaseUID {
				continue
			}
			found = true
			ledger.Spec.Reservations[i].Phase = phase
			if phase == platformv1alpha1.ReservationPhaseSuspended {
				ledger.Spec.Reservations[i].CPU = resource.Quantity{}
				ledger.Spec.Reservations[i].Memory = resource.Quantity{}
			} else {
				ledger.Spec.Reservations[i].CPU = demand.CPU.DeepCopy()
				ledger.Spec.Reservations[i].Memory = demand.Memory.DeepCopy()
			}
		}
		if !found {
			return nil
		}
		return c.Update(ctx, ledger)
	})
}

// LoadTotals returns occupancy for a cluster ledger.
func LoadTotals(ctx context.Context, c client.Client, cluster string) (Totals, error) {
	var totals Totals
	ledger := &platformv1alpha1.ClusterCapacityLedger{}
	if err := c.Get(ctx, types.NamespacedName{Name: LedgerName(cluster)}, ledger); err != nil {
		if apierrors.IsNotFound(err) {
			return totals, nil
		}
		return totals, err
	}
	return TotalsFromLedger(ledger), nil
}

// TotalsFromLedger sums reservation occupancy.
func TotalsFromLedger(ledger *platformv1alpha1.ClusterCapacityLedger) Totals {
	return TotalsFromLedgerExcept(ledger, "")
}

// TotalsFromLedgerExcept sums occupancy excluding one lease UID.
func TotalsFromLedgerExcept(ledger *platformv1alpha1.ClusterCapacityLedger, leaseUID string) Totals {
	var t Totals
	if ledger == nil {
		return t
	}
	for _, r := range ledger.Spec.Reservations {
		if leaseUID != "" && r.LeaseUID == leaseUID {
			continue
		}
		slots := r.Slots
		if slots <= 0 {
			slots = 1
		}
		t.Leases += slots
		t.ReservedCPU = addQty(t.ReservedCPU, r.CPU)
		t.ReservedMemory = addQty(t.ReservedMemory, r.Memory)
		if r.Phase == platformv1alpha1.ReservationPhaseReserved {
			t.PendingCPU = addQty(t.PendingCPU, r.CPU)
			t.PendingMemory = addQty(t.PendingMemory, r.Memory)
		}
	}
	return t
}

// FindReservation returns the reservation for a lease UID, if present.
func FindReservation(ledger *platformv1alpha1.ClusterCapacityLedger, leaseUID string) *platformv1alpha1.CapacityReservation {
	if ledger == nil {
		return nil
	}
	for i := range ledger.Spec.Reservations {
		if ledger.Spec.Reservations[i].LeaseUID == leaseUID {
			return &ledger.Spec.Reservations[i]
		}
	}
	return nil
}

func getOrCreateLedger(ctx context.Context, c client.Client, name string) (*platformv1alpha1.ClusterCapacityLedger, error) {
	ledger := &platformv1alpha1.ClusterCapacityLedger{}
	err := c.Get(ctx, types.NamespacedName{Name: name}, ledger)
	if err == nil {
		return ledger, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	ledger = &platformv1alpha1.ClusterCapacityLedger{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: platformv1alpha1.ClusterCapacityLedgerSpec{
			ClusterName: name,
		},
	}
	if err := c.Create(ctx, ledger); err != nil {
		if apierrors.IsAlreadyExists(err) {
			if getErr := c.Get(ctx, types.NamespacedName{Name: name}, ledger); getErr != nil {
				return nil, getErr
			}
			return ledger, nil
		}
		return nil, err
	}
	return ledger, nil
}

func applyReservation(ledger *platformv1alpha1.ClusterCapacityLedger, req ReserveRequest) error {
	existing := FindReservation(ledger, req.LeaseUID)
	totals := TotalsFromLedger(ledger)
	if existing != nil {
		slots := existing.Slots
		if slots <= 0 {
			slots = 1
		}
		totals.Leases -= slots
		totals.ReservedCPU.Sub(existing.CPU)
		totals.ReservedMemory.Sub(existing.Memory)
		if existing.Phase == platformv1alpha1.ReservationPhaseReserved {
			totals.PendingCPU.Sub(existing.CPU)
			totals.PendingMemory.Sub(existing.Memory)
		}
	}

	demand := req.Demand
	if req.Phase == platformv1alpha1.ReservationPhaseSuspended {
		demand.CPU = resource.Quantity{}
		demand.Memory = resource.Quantity{}
	}
	if demand.Slots <= 0 {
		demand.Slots = 1
	}

	if req.Budget.MaxActiveLeases != nil && totals.Leases+demand.Slots > *req.Budget.MaxActiveLeases {
		return fmt.Errorf("%w: leases %d/%d", ErrBudgetExceeded, totals.Leases+demand.Slots, *req.Budget.MaxActiveLeases)
	}
	nextCPU := addQty(totals.ReservedCPU, demand.CPU)
	nextMem := addQty(totals.ReservedMemory, demand.Memory)
	if req.Budget.MaxCPU != nil && nextCPU.Cmp(*req.Budget.MaxCPU) > 0 {
		return fmt.Errorf("%w: cpu %s > %s", ErrBudgetExceeded, nextCPU.String(), req.Budget.MaxCPU.String())
	}
	if req.Budget.MaxMemory != nil && nextMem.Cmp(*req.Budget.MaxMemory) > 0 {
		return fmt.Errorf("%w: memory %s > %s", ErrBudgetExceeded, nextMem.String(), req.Budget.MaxMemory.String())
	}
	if req.EnforceFit && !Fits(req.Telemetry, totals.PendingCPU, totals.PendingMemory, demand.CPU, demand.Memory) {
		return fmt.Errorf("%w: estimated remaining resources insufficient", ErrBudgetExceeded)
	}

	entry := platformv1alpha1.CapacityReservation{
		LeaseName: req.LeaseName,
		LeaseUID:  req.LeaseUID,
		CPU:       demand.CPU.DeepCopy(),
		Memory:    demand.Memory.DeepCopy(),
		Slots:     demand.Slots,
		Phase:     req.Phase,
		CreatedAt: metav1.NewTime(req.Now),
	}
	if existing != nil {
		entry.CreatedAt = existing.CreatedAt
		for i := range ledger.Spec.Reservations {
			if ledger.Spec.Reservations[i].LeaseUID == req.LeaseUID {
				ledger.Spec.Reservations[i] = entry
				return nil
			}
		}
	}
	ledger.Spec.Reservations = append(ledger.Spec.Reservations, entry)
	return nil
}
