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
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
)

// Decision is the outcome of cluster placement for one lease.
type Decision struct {
	// ClusterName is "local" or a ClusterTarget name.
	ClusterName string
	// Pending means no eligible target matched; retry later (not a permanent failure).
	Pending bool
	// Message explains Pending or selection context.
	Message string
	// Reselected is true when a prior sticky selection was discarded before provisioning.
	Reselected bool
	// Strategy is the scoring strategy used for this decision.
	Strategy platformv1alpha1.PlacementStrategy
	// Report is the explainability snapshot.
	Report *platformv1alpha1.PlacementDecisionStatus
}

// Options tunes Decide.
type Options struct {
	// ActiveLeaseCounts maps ClusterTarget name → soft active lease count.
	// When nil, capacity from ClusterTarget.status.capacity is used.
	ActiveLeaseCounts map[string]int32
	// Now is used for stale telemetry checks. Zero means time.Now.
	Now time.Time
	// Ledgers maps cluster name to reservation totals. Optional.
	Ledgers map[string]capacity.Totals
	// Demand is the estimated resource reservation for this lease.
	Demand capacity.Demand
}

// StatusClusterNameIndex is the field indexer key for status.cluster.name.
const StatusClusterNameIndex = ".status.cluster.name"

// ValidateExclusive rejects clusterRef + placement together.
func ValidateExclusive(spec platformv1alpha1.EnvironmentLeaseSpec) error {
	hasRef := spec.ClusterRef != nil && spec.ClusterRef.Name != ""
	hasPlacement := spec.Placement != nil
	if hasRef && hasPlacement {
		return fmt.Errorf("clusterRef and placement are mutually exclusive")
	}
	return nil
}

// Decide picks a stable target for the lease.
//
// Precedence:
//  1. clusterRef → exact target (policy-constrained)
//  2. sticky status.cluster when already provisioned (status.namespace set) — never migrate
//  3. sticky status.cluster when not provisioned and target still eligible
//  4. placement / policy default selector → hard constraints, then strategy score
//  5. neither → local
//
// Before Namespace exists, an unhealthy/disabled sticky target may be reselected.
// After provisioning begins, selection is sticky (no automatic migration).
func Decide(
	ctx context.Context,
	hub client.Client,
	leaseObj *platformv1alpha1.EnvironmentLease,
	policy *platformv1alpha1.EnvironmentLeasePolicy,
	opts Options,
) (Decision, error) {
	if err := ValidateExclusive(leaseObj.Spec); err != nil {
		return Decision{}, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	if opts.Demand.Slots == 0 {
		opts.Demand = capacity.DemandFromLease(leaseObj)
	}

	strategy := resolveStrategy(leaseObj, policy)
	policySel, err := selectorFromPlacement(policyPlacement(policy))
	if err != nil {
		return Decision{}, fmt.Errorf("policy placement selector: %w", err)
	}
	leaseSel, err := selectorFromPlacement(leaseObj.Spec.Placement)
	if err != nil {
		return Decision{}, fmt.Errorf("lease placement selector: %w", err)
	}

	needsPlacement := leaseObj.Spec.Placement != nil ||
		(policy != nil && policy.Spec.Placement != nil && policy.Spec.Placement.Selector != nil)

	provisioned := leaseObj.Status.Namespace != ""
	sticky := ""
	if leaseObj.Status.Cluster != nil {
		sticky = leaseObj.Status.Cluster.Name
	}

	// After a Namespace exists, never follow a mutated clusterRef or selector.
	if provisioned && sticky != "" {
		return stickyDecision(sticky, strategy, "sticky placement after provisioning; migration refused"), nil
	}

	// 1. Explicit clusterRef
	if leaseObj.Spec.ClusterRef != nil && leaseObj.Spec.ClusterRef.Name != "" {
		name := leaseObj.Spec.ClusterRef.Name
		target, err := getTarget(ctx, hub, name)
		if err != nil {
			return Decision{}, err
		}
		if err := enforcePolicyOnTarget(target, policySel); err != nil {
			return Decision{}, err
		}
		return stickyDecision(name, strategy, "explicit clusterRef"), nil
	}

	// 2–3. Sticky selection
	if sticky != "" && sticky != platformv1alpha1.LocalClusterName {
		target, err := getTarget(ctx, hub, sticky)
		if err == nil && matchesSelectors(target, leaseSel, policySel) &&
			targetHealthyEnabled(target) {
			return stickyDecision(sticky, strategy, "sticky placement before provisioning"), nil
		}
		if provisioned {
			return stickyDecision(sticky, strategy, "sticky placement after provisioning; migration refused"), nil
		}
		if needsPlacement {
			d, err := selectFromCandidates(ctx, hub, leaseObj, policy, leaseSel, policySel, opts, strategy)
			if err != nil {
				return Decision{}, err
			}
			d.Reselected = true
			return d, nil
		}
		d := stickyDecision(platformv1alpha1.LocalClusterName, strategy, "reselected local after sticky target became ineligible")
		d.Reselected = true
		return d, nil
	}
	if sticky == platformv1alpha1.LocalClusterName && provisioned {
		return stickyDecision(platformv1alpha1.LocalClusterName, strategy, "sticky local placement"), nil
	}

	// 4. Placement / policy-as-default
	if needsPlacement {
		return selectFromCandidates(ctx, hub, leaseObj, policy, leaseSel, policySel, opts, strategy)
	}

	// 5. Local default
	return stickyDecision(platformv1alpha1.LocalClusterName, strategy, "no clusterRef or placement; using local cluster"), nil
}

// Explain recomputes a placement report without requiring a prior status snapshot.
// Sticky selection is preserved, but candidates and rejections are still listed.
func Explain(
	ctx context.Context,
	hub client.Client,
	leaseObj *platformv1alpha1.EnvironmentLease,
	policy *platformv1alpha1.EnvironmentLeasePolicy,
	opts Options,
) (Decision, error) {
	d, err := Decide(ctx, hub, leaseObj, policy, opts)
	if err != nil {
		return d, err
	}
	if d.Report != nil && len(d.Report.Candidates) > 0 {
		return d, nil
	}
	if leaseObj.Spec.Placement == nil && (policy == nil || policy.Spec.Placement == nil) {
		return d, nil
	}
	clone := leaseObj.DeepCopy()
	clone.Status.Namespace = ""
	clone.Status.Cluster = nil
	if opts.Ledgers == nil {
		opts.Ledgers = loadLedgerTotalsExcept(ctx, hub, string(leaseObj.UID))
	}
	if opts.ActiveLeaseCounts != nil {
		counts := map[string]int32{}
		for k, v := range opts.ActiveLeaseCounts {
			counts[k] = v
		}
		if leaseObj.Status.Cluster != nil && counts[leaseObj.Status.Cluster.Name] > 0 {
			counts[leaseObj.Status.Cluster.Name]--
		}
		opts.ActiveLeaseCounts = counts
	}
	full, ferr := Decide(ctx, hub, clone, policy, opts)
	if ferr != nil || full.Report == nil {
		return d, ferr
	}
	if d.Report == nil {
		d.Report = full.Report
		return d, nil
	}
	d.Report.Candidates = full.Report.Candidates
	d.Report.Rejected = full.Report.Rejected
	if d.Report.Selected == "" {
		d.Report.Selected = d.ClusterName
	}
	return d, nil
}

func stickyDecision(name string, strategy platformv1alpha1.PlacementStrategy, reason string) Decision {
	return Decision{
		ClusterName: name,
		Strategy:    strategy,
		Message:     reason,
		Report: &platformv1alpha1.PlacementDecisionStatus{
			Strategy: strategy,
			Selected: name,
			Reason:   reason,
		},
	}
}

func policyPlacement(policy *platformv1alpha1.EnvironmentLeasePolicy) *platformv1alpha1.PlacementSpec {
	if policy == nil {
		return nil
	}
	return policy.Spec.Placement
}

func selectorFromPlacement(p *platformv1alpha1.PlacementSpec) (labels.Selector, error) {
	if p == nil || p.Selector == nil {
		return nil, nil
	}
	return metav1.LabelSelectorAsSelector(p.Selector)
}

func enforcePolicyOnTarget(target *platformv1alpha1.ClusterTarget, policySel labels.Selector) error {
	if policySel == nil || policySel.Empty() {
		return nil
	}
	if !policySel.Matches(labels.Set(target.SchedulingLabels())) {
		return fmt.Errorf("%s: ClusterTarget %q does not match policy placement selector",
			platformv1alpha1.ReasonPolicyViolation, target.Name)
	}
	return nil
}

func getTarget(ctx context.Context, hub client.Client, name string) (*platformv1alpha1.ClusterTarget, error) {
	target := &platformv1alpha1.ClusterTarget{}
	if err := hub.Get(ctx, types.NamespacedName{Name: name}, target); err != nil {
		return nil, fmt.Errorf("get ClusterTarget %q: %w", name, err)
	}
	return target, nil
}

func matchesSelectors(target *platformv1alpha1.ClusterTarget, leaseSel, policySel labels.Selector) bool {
	ls := labels.Set(target.SchedulingLabels())
	if leaseSel != nil && !leaseSel.Matches(ls) {
		return false
	}
	if policySel != nil && !policySel.Matches(ls) {
		return false
	}
	return true
}

func targetHealthyEnabled(target *platformv1alpha1.ClusterTarget) bool {
	if target == nil || !target.DeletionTimestamp.IsZero() || !target.Spec.IsEnabled() {
		return false
	}
	return meta.IsStatusConditionTrue(target.Status.Conditions, platformv1alpha1.ClusterTargetConditionReady)
}

func underSoftCapacity(target *platformv1alpha1.ClusterTarget, counts map[string]int32) bool {
	if target.Spec.MaxActiveLeases == nil {
		return true
	}
	active := int32(0)
	if counts != nil {
		active = counts[target.Name]
	} else if target.Status.Capacity != nil {
		active = target.Status.Capacity.ActiveLeases
	}
	return active < *target.Spec.MaxActiveLeases
}

func selectFromCandidates(
	ctx context.Context,
	hub client.Client,
	leaseObj *platformv1alpha1.EnvironmentLease,
	policy *platformv1alpha1.EnvironmentLeasePolicy,
	leaseSel, policySel labels.Selector,
	opts Options,
	strategy platformv1alpha1.PlacementStrategy,
) (Decision, error) {
	var list platformv1alpha1.ClusterTargetList
	if err := hub.List(ctx, &list); err != nil {
		return Decision{}, fmt.Errorf("list ClusterTargets: %w", err)
	}
	counts := opts.ActiveLeaseCounts
	if counts == nil {
		counts = map[string]int32{}
		for i := range list.Items {
			if list.Items[i].Status.Capacity != nil {
				counts[list.Items[i].Name] = list.Items[i].Status.Capacity.ActiveLeases
			}
		}
	}
	ledgers := opts.Ledgers
	if ledgers == nil {
		ledgers = loadLedgerTotals(ctx, hub)
	}

	views := make([]clusterView, 0, len(list.Items))
	rejected := make([]platformv1alpha1.PlacementCandidateStatus, 0)
	for i := range list.Items {
		t := &list.Items[i]
		view := clusterView{
			Target:   t,
			Snapshot: capacity.FromStatus(t.Status.Capacity),
			Totals:   ledgers[t.Name],
			Active:   counts[t.Name],
		}
		if reason := evaluateConstraints(view, leaseSel, policySel, opts.Demand, strategy, opts.Now, counts); reason != "" {
			rejected = append(rejected, platformv1alpha1.PlacementCandidateStatus{
				Name: t.Name, Rejected: true, Reason: reason,
			})
			continue
		}
		views = append(views, view)
	}

	report := &platformv1alpha1.PlacementDecisionStatus{
		Strategy: strategy,
		Rejected: boundReport(rejected),
	}
	if len(views) == 0 {
		report.Reason = "no matching Ready ClusterTarget for placement selector"
		return Decision{
			Pending:  true,
			Message:  report.Reason,
			Strategy: strategy,
			Report:   report,
		}, nil
	}

	var selected string
	var scored []ScoredCandidate
	if strategy == platformv1alpha1.PlacementStrategyStableHash || strategy == "" {
		candidates := make([]*platformv1alpha1.ClusterTarget, 0, len(views))
		for i := range views {
			candidates = append(candidates, views[i].Target)
			report.Candidates = append(report.Candidates, platformv1alpha1.PlacementCandidateStatus{
				Name: views[i].Target.Name, Reason: "eligible for stable hash",
			})
		}
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].Name < candidates[j].Name
		})
		sort.Slice(report.Candidates, func(i, j int) bool {
			return report.Candidates[i].Name < report.Candidates[j].Name
		})
		selected = pickStable(leaseObj, candidates)
		report.Reason = fmt.Sprintf("stable hash of lease identity among %d eligible clusters", len(candidates))
	} else {
		scored = scoreCandidates(views, strategy, preferredRegion(leaseObj, policy))
		for _, s := range scored {
			report.Candidates = append(report.Candidates, platformv1alpha1.PlacementCandidateStatus{
				Name: s.Name, Score: s.Score, Reason: s.Reason,
			})
		}
		selected = pickScored(scored)
		report.Reason = fmt.Sprintf("%s selected %s with deterministic name tie-break", strategy, selected)
	}
	report.Selected = selected
	report.Candidates = boundReport(report.Candidates)
	return Decision{
		ClusterName: selected,
		Message:     report.Reason,
		Strategy:    strategy,
		Report:      report,
	}, nil
}

func boundReport(in []platformv1alpha1.PlacementCandidateStatus) []platformv1alpha1.PlacementCandidateStatus {
	if len(in) <= platformv1alpha1.MaxPlacementReportEntries {
		return in
	}
	return in[:platformv1alpha1.MaxPlacementReportEntries]
}

func loadLedgerTotals(ctx context.Context, hub client.Client) map[string]capacity.Totals {
	return loadLedgerTotalsExcept(ctx, hub, "")
}

func loadLedgerTotalsExcept(ctx context.Context, hub client.Client, leaseUID string) map[string]capacity.Totals {
	out := map[string]capacity.Totals{}
	var list platformv1alpha1.ClusterCapacityLedgerList
	if err := hub.List(ctx, &list); err != nil {
		return out
	}
	for i := range list.Items {
		totals := capacity.TotalsFromLedgerExcept(&list.Items[i], leaseUID)
		out[list.Items[i].Spec.ClusterName] = totals
		if list.Items[i].Spec.ClusterName == "" {
			out[list.Items[i].Name] = totals
		}
	}
	return out
}

// pickStable chooses deterministically via lease UID hash among sorted candidates.
func pickStable(leaseObj *platformv1alpha1.EnvironmentLease, candidates []*platformv1alpha1.ClusterTarget) string {
	key := string(leaseObj.UID)
	if key == "" {
		key = leaseObj.Name
	}
	sum := sha256.Sum256([]byte(key))
	idx := binary.BigEndian.Uint64(sum[:8]) % uint64(len(candidates))
	return candidates[idx].Name
}

// CountActiveLeases returns soft counts of leases per status.cluster.name.
func CountActiveLeases(ctx context.Context, hub client.Client) (map[string]int32, error) {
	var list platformv1alpha1.EnvironmentLeaseList
	if err := hub.List(ctx, &list); err != nil {
		return nil, err
	}
	out := map[string]int32{}
	for i := range list.Items {
		l := &list.Items[i]
		if !l.DeletionTimestamp.IsZero() {
			continue
		}
		if l.Status.Cluster == nil || l.Status.Cluster.Name == "" ||
			l.Status.Cluster.Name == platformv1alpha1.LocalClusterName {
			continue
		}
		if l.Status.Phase == platformv1alpha1.LeasePhaseExpired {
			continue
		}
		out[l.Status.Cluster.Name]++
	}
	return out, nil
}

// StatusFromDecision copies a Decision into lease status.
func StatusFromDecision(d Decision) *platformv1alpha1.PlacementDecisionStatus {
	if d.Report != nil {
		return d.Report
	}
	return &platformv1alpha1.PlacementDecisionStatus{
		Strategy: d.Strategy,
		Selected: d.ClusterName,
		Reason:   d.Message,
	}
}
