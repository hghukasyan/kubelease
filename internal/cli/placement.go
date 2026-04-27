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

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
	"github.com/hghukasyan/kubelease/internal/placement"
)

func newPlacementCommand(gf *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "placement",
		Short: "Explain EnvironmentLease placement decisions",
	}
	cmd.AddCommand(newPlacementExplainCommand(gf))
	return cmd
}

func newPlacementExplainCommand(gf *GlobalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "explain LEASE",
		Short: "Show candidate clusters, rejected constraints, scores, and selection reason",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newClient(gf)
			if err != nil {
				return err
			}
			return runPlacementExplain(cmd.Context(), c, gf, args[0])
		},
	}
}

func runPlacementExplain(ctx context.Context, c client.Client, gf *GlobalFlags, name string) error {
	leaseObj := &platformv1alpha1.EnvironmentLease{}
	if err := c.Get(ctx, types.NamespacedName{Name: name}, leaseObj); err != nil {
		return err
	}
	var pol *platformv1alpha1.EnvironmentLeasePolicy
	if leaseObj.Spec.PolicyRef != nil && leaseObj.Spec.PolicyRef.Name != "" {
		pol = &platformv1alpha1.EnvironmentLeasePolicy{}
		if err := c.Get(ctx, types.NamespacedName{Name: leaseObj.Spec.PolicyRef.Name}, pol); err != nil {
			return err
		}
	}
	counts, err := placement.CountActiveLeases(ctx, c)
	if err != nil {
		return err
	}
	decision, err := placement.Explain(ctx, c, leaseObj, pol, placement.Options{
		ActiveLeaseCounts: counts,
		Demand:            capacity.DemandFromLease(leaseObj),
	})
	if err != nil {
		return err
	}
	if isMachineOutput(gf.Output) {
		return printObject(leaseObj, gf.Output)
	}

	fmt.Printf("Lease:      %s\n", leaseObj.Name)
	if leaseObj.Status.Cluster != nil {
		fmt.Printf("Sticky:     %s\n", leaseObj.Status.Cluster.Name)
	}
	fmt.Printf("Strategy:   %s\n", decision.Strategy)
	if decision.Pending {
		fmt.Printf("Selected:   (pending)\n")
	} else {
		fmt.Printf("Selected:   %s\n", decision.ClusterName)
	}
	fmt.Printf("Reason:     %s\n", decision.Message)
	if leaseObj.Status.Placement != nil && leaseObj.Status.Placement.Reason != "" {
		fmt.Printf("Recorded:   %s\n", leaseObj.Status.Placement.Reason)
	}
	fmt.Println()
	fmt.Println("Candidates:")
	report := placement.StatusFromDecision(decision)
	if len(report.Candidates) == 0 {
		fmt.Println("  (none)")
	}
	for _, cnd := range report.Candidates {
		fmt.Printf("  - %s  score=%d  %s\n", cnd.Name, cnd.Score, cnd.Reason)
	}
	fmt.Println("Rejected:")
	if len(report.Rejected) == 0 {
		fmt.Println("  (none)")
	}
	for _, rej := range report.Rejected {
		fmt.Printf("  - %s  %s\n", rej.Name, rej.Reason)
	}
	fmt.Println()
	fmt.Println("Scores use estimated capacity, not guaranteed schedulability.")
	return nil
}
