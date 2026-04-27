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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// CollectOrphans removes reservations whose leases are gone or fully cleaned up.
// Failed provisioning without a Namespace also releases the hold so retries can
// compete fairly after a controller restart.
func CollectOrphans(ctx context.Context, c client.Client, ledger *platformv1alpha1.ClusterCapacityLedger) (int, error) {
	if ledger == nil {
		return 0, nil
	}
	removed := 0
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		current := &platformv1alpha1.ClusterCapacityLedger{}
		if err := c.Get(ctx, types.NamespacedName{Name: ledger.Name}, current); err != nil {
			return err
		}
		kept := make([]platformv1alpha1.CapacityReservation, 0, len(current.Spec.Reservations))
		removed = 0
		for _, r := range current.Spec.Reservations {
			keep, err := reservationStillValid(ctx, c, r)
			if err != nil {
				return err
			}
			if keep {
				kept = append(kept, r)
				continue
			}
			removed++
		}
		if removed == 0 {
			return nil
		}
		current.Spec.Reservations = kept
		return c.Update(ctx, current)
	})
	return removed, err
}

func reservationStillValid(ctx context.Context, c client.Client, r platformv1alpha1.CapacityReservation) (bool, error) {
	lease := &platformv1alpha1.EnvironmentLease{}
	err := c.Get(ctx, types.NamespacedName{Name: r.LeaseName}, lease)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get lease %s: %w", r.LeaseName, err)
	}
	if string(lease.UID) != r.LeaseUID {
		return false, nil
	}
	if !lease.DeletionTimestamp.IsZero() && lease.Status.Namespace == "" {
		return false, nil
	}
	if lease.Status.Phase == platformv1alpha1.LeasePhaseExpired && lease.Status.Namespace == "" {
		return false, nil
	}
	if lease.Status.Phase == platformv1alpha1.LeasePhaseFailed && lease.Status.Namespace == "" {
		return false, nil
	}
	return true, nil
}
