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

package lease

import (
	"time"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// HibernationAction is the next hibernation step for a provisioned lease.
type HibernationAction string

const (
	HibernationNone     HibernationAction = ""
	HibernationSuspend  HibernationAction = "Suspend"
	HibernationResume   HibernationAction = "Resume"
	HibernationHold     HibernationAction = "Hold"
	HibernationContinue HibernationAction = "Continue"
)

// HibernationDecision is the reconcile intent derived from spec, status, and clock.
type HibernationDecision struct {
	Action  HibernationAction
	Trigger platformv1alpha1.SuspensionTrigger
}

// DecideHibernation returns the hibernation action for a non-expired lease.
// Expiration is evaluated by the caller and always wins.
func DecideHibernation(leaseObj *platformv1alpha1.EnvironmentLease, now time.Time) HibernationDecision {
	if leaseObj == nil {
		return HibernationDecision{}
	}
	phase := leaseObj.Status.Phase
	if phase == platformv1alpha1.LeasePhaseSuspending {
		return HibernationDecision{Action: HibernationContinue, Trigger: suspensionTrigger(leaseObj)}
	}
	if phase == platformv1alpha1.LeasePhaseResuming {
		return HibernationDecision{Action: HibernationContinue, Trigger: suspensionTrigger(leaseObj)}
	}

	enabled := leaseObj.Spec.SuspensionEnabled()
	snapshot := hasSuspensionSnapshot(leaseObj)

	if phase == platformv1alpha1.LeasePhaseSuspended ||
		(snapshot && phase != platformv1alpha1.LeasePhaseActive && phase != platformv1alpha1.LeasePhaseExpiring) {
		if shouldResume(leaseObj, now) {
			return HibernationDecision{Action: HibernationResume, Trigger: suspensionTrigger(leaseObj)}
		}
		return HibernationDecision{Action: HibernationHold, Trigger: suspensionTrigger(leaseObj)}
	}

	if !enabled {
		if snapshot && shouldResume(leaseObj, now) {
			return HibernationDecision{Action: HibernationResume}
		}
		return HibernationDecision{}
	}

	if trigger, ok := suspendTrigger(leaseObj, now); ok {
		return HibernationDecision{Action: HibernationSuspend, Trigger: trigger}
	}
	return HibernationDecision{}
}

func suspendTrigger(leaseObj *platformv1alpha1.EnvironmentLease, now time.Time) (platformv1alpha1.SuspensionTrigger, bool) {
	pol := leaseObj.Spec.Suspension
	if pol.EffectiveDesiredState() == platformv1alpha1.SuspensionDesiredSuspended {
		return platformv1alpha1.SuspensionTriggerDesiredState, true
	}
	idleAfter := pol.IdleAfterDuration()
	if idleAfter <= 0 {
		return "", false
	}
	last := leaseObj.Status.LastActivityAt
	if last == nil {
		last = leaseObj.Status.CreatedAt
	}
	if last == nil {
		return "", false
	}
	if !now.Before(last.Add(idleAfter)) {
		return platformv1alpha1.SuspensionTriggerIdleAfter, true
	}
	return "", false
}

func shouldResume(leaseObj *platformv1alpha1.EnvironmentLease, _ time.Time) bool {
	pol := leaseObj.Spec.Suspension
	if pol != nil && pol.EffectiveDesiredState() == platformv1alpha1.SuspensionDesiredSuspended {
		return false
	}
	// Suspension disabled or desired Active: explicit desiredState=Suspended is
	// the only hold for a manual suspend. Clearing the policy also resumes.
	trigger := suspensionTrigger(leaseObj)
	if trigger == platformv1alpha1.SuspensionTriggerDesiredState || trigger == "" {
		return pol == nil || pol.EffectiveDesiredState() == platformv1alpha1.SuspensionDesiredActive
	}

	// Idle auto-suspend leaves desiredState=Active, so resume needs a later signal.
	suspendedAt := time.Time{}
	if leaseObj.Status.Suspension != nil && leaseObj.Status.Suspension.SuspendedAt != nil {
		suspendedAt = leaseObj.Status.Suspension.SuspendedAt.Time
	} else if leaseObj.Status.Suspension != nil && leaseObj.Status.Suspension.StartedAt != nil {
		suspendedAt = leaseObj.Status.Suspension.StartedAt.Time
	}

	if pol != nil && pol.ResumeAt != nil && pol.ResumeAt.After(suspendedAt) {
		return true
	}
	strategy := platformv1alpha1.ResumeStrategyManual
	if pol != nil {
		strategy = pol.EffectiveResumeStrategy()
	}
	if strategy == platformv1alpha1.ResumeStrategyOnActivity &&
		leaseObj.Status.LastActivityAt != nil &&
		leaseObj.Status.LastActivityAt.After(suspendedAt) {
		return true
	}
	return false
}

func hasSuspensionSnapshot(leaseObj *platformv1alpha1.EnvironmentLease) bool {
	return leaseObj.Status.Suspension != nil && len(leaseObj.Status.Suspension.Workloads) > 0
}

func suspensionTrigger(leaseObj *platformv1alpha1.EnvironmentLease) platformv1alpha1.SuspensionTrigger {
	if leaseObj.Status.Suspension == nil {
		return ""
	}
	return leaseObj.Status.Suspension.Trigger
}

// HibernationRequeueAfter returns the wait until idleAfter, or 0 if not applicable.
func HibernationRequeueAfter(leaseObj *platformv1alpha1.EnvironmentLease, now time.Time) time.Duration {
	if leaseObj == nil || !leaseObj.Spec.SuspensionEnabled() {
		return 0
	}
	if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseSuspending ||
		leaseObj.Status.Phase == platformv1alpha1.LeasePhaseResuming {
		return 2 * time.Second
	}
	idleAfter := leaseObj.Spec.Suspension.IdleAfterDuration()
	if idleAfter <= 0 {
		return 0
	}
	if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseSuspended {
		return 0
	}
	last := leaseObj.Status.LastActivityAt
	if last == nil {
		last = leaseObj.Status.CreatedAt
	}
	if last == nil {
		return 0
	}
	deadline := last.Add(idleAfter)
	if !now.Before(deadline) {
		return 0
	}
	return deadline.Sub(now)
}

// IsHibernatingPhase reports whether the lease is in a hibernation phase.
func IsHibernatingPhase(phase platformv1alpha1.LeasePhase) bool {
	switch phase {
	case platformv1alpha1.LeasePhaseSuspending,
		platformv1alpha1.LeasePhaseSuspended,
		platformv1alpha1.LeasePhaseResuming:
		return true
	default:
		return false
	}
}
