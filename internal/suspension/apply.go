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
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// LoadInventory lists workloads in the managed Namespace.
func LoadInventory(ctx context.Context, c client.Client, namespace string) (Inventory, error) {
	var inv Inventory
	var deps appsv1.DeploymentList
	if err := c.List(ctx, &deps, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list Deployments: %w", err)
	}
	inv.Deployments = deps.Items

	var sts appsv1.StatefulSetList
	if err := c.List(ctx, &sts, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list StatefulSets: %w", err)
	}
	inv.StatefulSets = sts.Items

	var ds appsv1.DaemonSetList
	if err := c.List(ctx, &ds, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list DaemonSets: %w", err)
	}
	inv.DaemonSets = ds.Items

	var jobs batchv1.JobList
	if err := c.List(ctx, &jobs, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list Jobs: %w", err)
	}
	inv.Jobs = jobs.Items

	var cron batchv1.CronJobList
	if err := c.List(ctx, &cron, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list CronJobs: %w", err)
	}
	inv.CronJobs = cron.Items

	var hpas autoscalingv2.HorizontalPodAutoscalerList
	if err := c.List(ctx, &hpas, client.InNamespace(namespace)); err != nil {
		return inv, fmt.Errorf("list HorizontalPodAutoscalers: %w", err)
	}
	inv.HPAs = hpas.Items
	return inv, nil
}

// ScaleResult describes one replica mutation.
type ScaleResult struct {
	Name    string
	Skipped bool
	Reason  string
	Message string
}

// ScaleToZero sets replicas=0 when the live UID matches the snapshot.
func ScaleToZero(ctx context.Context, c client.Client, namespace string, snap platformv1alpha1.SuspendedWorkload) (ScaleResult, error) {
	return setReplicas(ctx, c, namespace, snap, 0)
}

// RestoreReplicas writes the snapshotted replica count when the UID still matches.
func RestoreReplicas(ctx context.Context, c client.Client, namespace string, snap platformv1alpha1.SuspendedWorkload) (ScaleResult, error) {
	return setReplicas(ctx, c, namespace, snap, snap.Replicas)
}

func setReplicas(
	ctx context.Context,
	c client.Client,
	namespace string,
	snap platformv1alpha1.SuspendedWorkload,
	replicas int32,
) (ScaleResult, error) {
	live := &appsv1.Deployment{}
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: snap.Name}, live)
	if apierrors.IsNotFound(err) {
		return ScaleResult{
			Name:    snap.Name,
			Skipped: true,
			Reason:  platformv1alpha1.ReasonWorkloadMissing,
			Message: fmt.Sprintf("Deployment/%s was deleted; skipping replica change", snap.Name),
		}, nil
	}
	if err != nil {
		return ScaleResult{}, fmt.Errorf("get Deployment %s/%s: %w", namespace, snap.Name, err)
	}
	if string(live.UID) != snap.UID {
		return ScaleResult{
			Name:    snap.Name,
			Skipped: true,
			Reason:  platformv1alpha1.ReasonWorkloadUIDMismatch,
			Message: fmt.Sprintf("Deployment/%s UID %s != snapshot %s; refusing to scale replacement", snap.Name, live.UID, snap.UID),
		}, nil
	}
	if EffectiveReplicas(live) == replicas {
		return ScaleResult{Name: snap.Name}, nil
	}
	patched := live.DeepCopy()
	patched.Spec.Replicas = ptr.To(replicas)
	if err := c.Patch(ctx, patched, client.MergeFrom(live)); err != nil {
		return ScaleResult{}, fmt.Errorf("patch Deployment %s/%s replicas=%d: %w", namespace, snap.Name, replicas, err)
	}
	return ScaleResult{Name: snap.Name}, nil
}

// DriftedFromZero reports matching UIDs whose replicas are not 0 while Suspended.
func DriftedFromZero(ctx context.Context, c client.Client, namespace string, workloads []platformv1alpha1.SuspendedWorkload) ([]string, error) {
	var drifted []string
	for _, snap := range workloads {
		live := &appsv1.Deployment{}
		err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: snap.Name}, live)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if string(live.UID) != snap.UID {
			continue
		}
		if EffectiveReplicas(live) != 0 {
			drifted = append(drifted, snap.Name)
		}
	}
	return drifted, nil
}
