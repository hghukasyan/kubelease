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

package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func newSuspendCommand(gf *GlobalFlags) *cobra.Command {
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "suspend NAME",
		Short: "Hibernate an EnvironmentLease without deleting durable state",
		Long: `Request suspension of an EnvironmentLease.

The controller scales explicitly opted-in Deployments (annotation
kubelease.io/suspend=true) to zero after persisting original replica counts.
PVCs, Secrets, and configuration are preserved. maxTTL and idleTTL still apply.

Unsafe workloads (HPA, GitOps, non-Deployment kinds) block suspension.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newClient(gf)
			if err != nil {
				return err
			}
			if err := runSuspend(cmd.Context(), c, args[0]); err != nil {
				return err
			}
			if !wait {
				return nil
			}
			return waitForPhase(cmd.Context(), c, args[0], timeout, platformv1alpha1.LeasePhaseSuspended)
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the lease is Suspended")
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Wait timeout")
	return cmd
}

func newResumeCommand(gf *GlobalFlags) *cobra.Command {
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "resume NAME",
		Short: "Resume a suspended EnvironmentLease",
		Long: `Request resume of a hibernated EnvironmentLease.

The controller restores snapshotted replica counts only when Deployment UIDs
still match. Resume never extends hard TTL or maxTTL.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newClient(gf)
			if err != nil {
				return err
			}
			if err := runResume(cmd.Context(), c, args[0], time.Now().UTC()); err != nil {
				return err
			}
			if !wait {
				return nil
			}
			return waitForPhase(cmd.Context(), c, args[0], timeout,
				platformv1alpha1.LeasePhaseActive, platformv1alpha1.LeasePhaseExpiring)
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the lease is Active")
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Wait timeout")
	return cmd
}

func runSuspend(ctx context.Context, c client.Client, name string) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		leaseObj := &platformv1alpha1.EnvironmentLease{}
		if err := c.Get(ctx, types.NamespacedName{Name: name}, leaseObj); err != nil {
			return err
		}
		if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseSuspended {
			fmt.Printf("EnvironmentLease/%s is already Suspended\n", name)
			return nil
		}
		patched := leaseObj.DeepCopy()
		if patched.Spec.Suspension == nil {
			patched.Spec.Suspension = &platformv1alpha1.SuspensionPolicy{
				ResumeStrategy: platformv1alpha1.ResumeStrategyManual,
			}
		}
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		if err := c.Patch(ctx, patched, client.MergeFrom(leaseObj)); err != nil {
			return err
		}
		fmt.Printf("EnvironmentLease/%s suspend requested\n", name)
		fmt.Println("Controller will snapshot opted-in Deployments, then scale them to zero.")
		return nil
	})
}

func runResume(ctx context.Context, c client.Client, name string, now time.Time) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		leaseObj := &platformv1alpha1.EnvironmentLease{}
		if err := c.Get(ctx, types.NamespacedName{Name: name}, leaseObj); err != nil {
			return err
		}
		if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseActive ||
			leaseObj.Status.Phase == platformv1alpha1.LeasePhaseExpiring {
			if leaseObj.Spec.Suspension == nil ||
				leaseObj.Spec.Suspension.EffectiveDesiredState() == platformv1alpha1.SuspensionDesiredActive {
				fmt.Printf("EnvironmentLease/%s is already Active\n", name)
				return nil
			}
		}
		patched := leaseObj.DeepCopy()
		if patched.Spec.Suspension == nil {
			return fmt.Errorf("lease %s has no suspension policy and is not hibernated", name)
		}
		nowMeta := metav1.NewTime(now)
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredActive
		patched.Spec.Suspension.ResumeAt = &nowMeta
		if err := c.Patch(ctx, patched, client.MergeFrom(leaseObj)); err != nil {
			return err
		}

		// Record activity so idleAfter does not immediately re-suspend.
		if err := c.Get(ctx, types.NamespacedName{Name: name}, leaseObj); err != nil {
			return err
		}
		statusPatch := leaseObj.DeepCopy()
		statusPatch.Status.LastActivityAt = &nowMeta
		if err := c.Status().Patch(ctx, statusPatch, client.MergeFrom(leaseObj)); err != nil {
			return err
		}

		fmt.Printf("EnvironmentLease/%s resume requested\n", name)
		fmt.Println("Hard TTL / maxTTL are unchanged.")
		if leaseObj.Status.ExpiresAt != nil {
			fmt.Printf("Hard expires: %s\n", leaseObj.Status.ExpiresAt.UTC().Format(time.RFC3339))
		}
		return nil
	})
}

func waitForPhase(ctx context.Context, c client.Client, name string, timeout time.Duration, phases ...platformv1alpha1.LeasePhase) error {
	deadline := time.Now().Add(timeout)
	want := map[platformv1alpha1.LeasePhase]struct{}{}
	for _, p := range phases {
		want[p] = struct{}{}
	}
	for time.Now().Before(deadline) {
		current := &platformv1alpha1.EnvironmentLease{}
		if err := c.Get(ctx, types.NamespacedName{Name: name}, current); err != nil {
			return err
		}
		if _, ok := want[current.Status.Phase]; ok {
			fmt.Printf("EnvironmentLease/%s is %s\n", name, current.Status.Phase)
			return nil
		}
		if current.Status.Phase == platformv1alpha1.LeasePhaseFailed {
			return fmt.Errorf("lease failed while waiting")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("timed out waiting for EnvironmentLease/%s", name)
}
