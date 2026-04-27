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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Discover lists Nodes and Pods and estimates allocatable vs requested resources.
// Unschedulable or NotReady nodes are excluded from allocatable capacity.
// Terminal Pods are excluded from requested capacity.
func Discover(ctx context.Context, c client.Client, now time.Time) (Snapshot, error) {
	var snap Snapshot
	if c == nil {
		return snap, fmt.Errorf("capacity client is nil")
	}

	var nodes corev1.NodeList
	if err := c.List(ctx, &nodes); err != nil {
		return snap, fmt.Errorf("list nodes: %w", err)
	}
	var cpu, mem resource.Quantity
	for i := range nodes.Items {
		n := &nodes.Items[i]
		if n.Spec.Unschedulable || !nodeReady(n) {
			continue
		}
		if q, ok := n.Status.Allocatable[corev1.ResourceCPU]; ok {
			cpu.Add(q)
		}
		if q, ok := n.Status.Allocatable[corev1.ResourceMemory]; ok {
			mem.Add(q)
		}
	}

	var pods corev1.PodList
	if err := c.List(ctx, &pods); err != nil {
		return snap, fmt.Errorf("list pods: %w", err)
	}
	var reqCPU, reqMem resource.Quantity
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		addPodRequests(p, &reqCPU, &reqMem)
	}

	snap.AllocatableCPU = cpu
	snap.AllocatableMemory = mem
	snap.RequestedCPU = reqCPU
	snap.RequestedMemory = reqMem
	snap.ObservedAt = now.UTC()
	return snap, nil
}

func nodeReady(n *corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func addPodRequests(p *corev1.Pod, cpu, mem *resource.Quantity) {
	for _, c := range p.Spec.Containers {
		addContainerRequests(c, cpu, mem)
	}
	for _, c := range p.Spec.InitContainers {
		addContainerRequests(c, cpu, mem)
	}
}

func addContainerRequests(c corev1.Container, cpu, mem *resource.Quantity) {
	if q, ok := c.Resources.Requests[corev1.ResourceCPU]; ok {
		cpu.Add(q)
	}
	if q, ok := c.Resources.Requests[corev1.ResourceMemory]; ok {
		mem.Add(q)
	}
}
