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

package suspension

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// RequestEstimate is CPU/memory requests that would be released at replicas=0.
type RequestEstimate struct {
	CPU    resource.Quantity
	Memory resource.Quantity
}

// EstimateDeploymentRequests multiplies container requests by replica count.
// Init containers are ignored. This is not a cost or savings calculation.
func EstimateDeploymentRequests(d *appsv1.Deployment) RequestEstimate {
	replicas := EffectiveReplicas(d)
	var cpu, mem resource.Quantity
	for i := range d.Spec.Template.Spec.Containers {
		req := d.Spec.Template.Spec.Containers[i].Resources.Requests
		if q, ok := req[corev1.ResourceCPU]; ok {
			addScaled(&cpu, q, replicas)
		}
		if q, ok := req[corev1.ResourceMemory]; ok {
			addScaled(&mem, q, replicas)
		}
	}
	return RequestEstimate{CPU: cpu, Memory: mem}
}

func addScaled(total *resource.Quantity, q resource.Quantity, replicas int32) {
	if replicas <= 0 {
		return
	}
	scaled := q.DeepCopy()
	scaled.Mul(int64(replicas))
	total.Add(scaled)
}

// SumEstimates adds per-workload estimates stored on the snapshot.
func SumEstimates(workloads []platformv1alpha1.SuspendedWorkload) RequestEstimate {
	var cpu, mem resource.Quantity
	for _, w := range workloads {
		if w.CPURequest != "" {
			if q, err := resource.ParseQuantity(w.CPURequest); err == nil {
				cpu.Add(q)
			}
		}
		if w.MemoryRequest != "" {
			if q, err := resource.ParseQuantity(w.MemoryRequest); err == nil {
				mem.Add(q)
			}
		}
	}
	return RequestEstimate{CPU: cpu, Memory: mem}
}

// SnapshotWorkloads captures identity, replicas, and request estimates.
// Existing snapshot replica counts are preserved (crash after scale-down).
func SnapshotWorkloads(plan Plan, existing []platformv1alpha1.SuspendedWorkload) []platformv1alpha1.SuspendedWorkload {
	prev := map[string]platformv1alpha1.SuspendedWorkload{}
	for _, w := range existing {
		prev[w.Name] = w
	}
	out := make([]platformv1alpha1.SuspendedWorkload, 0, len(plan.Deployments))
	for i := range plan.Deployments {
		d := &plan.Deployments[i]
		if old, ok := prev[d.Name]; ok && old.UID == string(d.UID) {
			out = append(out, old)
			continue
		}
		est := EstimateDeploymentRequests(d)
		item := platformv1alpha1.SuspendedWorkload{
			Name:     d.Name,
			UID:      string(d.UID),
			Replicas: EffectiveReplicas(d),
		}
		if !est.CPU.IsZero() {
			item.CPURequest = est.CPU.String()
		}
		if !est.Memory.IsZero() {
			item.MemoryRequest = est.Memory.String()
		}
		out = append(out, item)
	}
	return out
}
