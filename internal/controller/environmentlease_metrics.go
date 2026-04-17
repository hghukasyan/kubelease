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

	"k8s.io/apimachinery/pkg/api/resource"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/metrics"
)

func (r *EnvironmentLeaseReconciler) refreshLeaseGauges(ctx context.Context) {
	var list platformv1alpha1.EnvironmentLeaseList
	if err := r.List(ctx, &list); err != nil {
		return
	}

	phaseCounts := map[string]float64{}
	var suspended float64
	var cpuMillis int64
	var memBytes int64

	for i := range list.Items {
		item := &list.Items[i]
		phase := string(item.Status.Phase)
		if phase == "" {
			phase = string(platformv1alpha1.LeasePhasePending)
		}
		phaseCounts[phase]++
		if item.Status.Phase != platformv1alpha1.LeasePhaseSuspended {
			continue
		}
		suspended++
		if item.Status.Suspension == nil {
			continue
		}
		if item.Status.Suspension.EstimatedReleasedCPU != "" {
			if q, err := resource.ParseQuantity(item.Status.Suspension.EstimatedReleasedCPU); err == nil {
				cpuMillis += q.MilliValue()
			}
		}
		if item.Status.Suspension.EstimatedReleasedMemory != "" {
			if q, err := resource.ParseQuantity(item.Status.Suspension.EstimatedReleasedMemory); err == nil {
				memBytes += q.Value()
			}
		}
	}

	metrics.Leases.Reset()
	for phase, n := range phaseCounts {
		metrics.Leases.WithLabelValues(phase).Set(n)
	}
	metrics.SuspendedEnvironments.Set(suspended)
	metrics.EstimatedReleasedCPURequests.Set(float64(cpuMillis) / 1000)
	metrics.EstimatedReleasedMemoryRequestsBytes.Set(float64(memBytes))
}
