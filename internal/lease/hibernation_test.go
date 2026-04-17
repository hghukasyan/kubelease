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
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func TestDecideHibernationDisabled(t *testing.T) {
	t.Parallel()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Status: platformv1alpha1.EnvironmentLeaseStatus{Phase: platformv1alpha1.LeasePhaseActive},
	}
	got := DecideHibernation(leaseObj, time.Now())
	if got.Action != HibernationNone {
		t.Fatalf("got %q, want none", got.Action)
	}
}

func TestDecideHibernationExplicitSuspendAndResume(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Suspension: &platformv1alpha1.SuspensionPolicy{
				DesiredState: platformv1alpha1.SuspensionDesiredSuspended,
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{Phase: platformv1alpha1.LeasePhaseActive},
	}
	got := DecideHibernation(leaseObj, now)
	if got.Action != HibernationSuspend || got.Trigger != platformv1alpha1.SuspensionTriggerDesiredState {
		t.Fatalf("suspend decision = %+v", got)
	}

	suspendedAt := metav1.NewTime(now)
	leaseObj.Status.Phase = platformv1alpha1.LeasePhaseSuspended
	leaseObj.Status.Suspension = &platformv1alpha1.SuspensionStatus{
		SuspendedAt: &suspendedAt,
		Trigger:     platformv1alpha1.SuspensionTriggerDesiredState,
		Workloads:   []platformv1alpha1.SuspendedWorkload{{Name: "web", UID: "u1", Replicas: 2}},
	}
	got = DecideHibernation(leaseObj, now)
	if got.Action != HibernationHold {
		t.Fatalf("expected hold while desired Suspended, got %+v", got)
	}

	leaseObj.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredActive
	got = DecideHibernation(leaseObj, now)
	if got.Action != HibernationResume {
		t.Fatalf("expected resume after desired Active, got %+v", got)
	}
}

func TestDecideHibernationIdleManualResume(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	last := metav1.NewTime(now.Add(-31 * time.Minute))
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Suspension: &platformv1alpha1.SuspensionPolicy{
				IdleAfter:      &metav1.Duration{Duration: 30 * time.Minute},
				ResumeStrategy: platformv1alpha1.ResumeStrategyManual,
				DesiredState:   platformv1alpha1.SuspensionDesiredActive,
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Phase:          platformv1alpha1.LeasePhaseActive,
			LastActivityAt: &last,
		},
	}
	got := DecideHibernation(leaseObj, now)
	if got.Action != HibernationSuspend || got.Trigger != platformv1alpha1.SuspensionTriggerIdleAfter {
		t.Fatalf("idle suspend = %+v", got)
	}

	suspendedAt := metav1.NewTime(now)
	leaseObj.Status.Phase = platformv1alpha1.LeasePhaseSuspended
	leaseObj.Status.Suspension = &platformv1alpha1.SuspensionStatus{
		SuspendedAt: &suspendedAt,
		Trigger:     platformv1alpha1.SuspensionTriggerIdleAfter,
		Workloads:   []platformv1alpha1.SuspendedWorkload{{Name: "web", UID: "u1", Replicas: 1}},
	}
	// Touch alone must not resume under Manual.
	touched := metav1.NewTime(now.Add(time.Minute))
	leaseObj.Status.LastActivityAt = &touched
	got = DecideHibernation(leaseObj, now.Add(time.Minute))
	if got.Action != HibernationHold {
		t.Fatalf("manual idle suspend should hold after touch, got %+v", got)
	}

	resumeAt := metav1.NewTime(now.Add(2 * time.Minute))
	leaseObj.Spec.Suspension.ResumeAt = &resumeAt
	got = DecideHibernation(leaseObj, now.Add(2*time.Minute))
	if got.Action != HibernationResume {
		t.Fatalf("expected resume after resumeAt, got %+v", got)
	}
}

func TestDecideHibernationOnActivity(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	suspendedAt := metav1.NewTime(now)
	last := metav1.NewTime(now.Add(time.Minute))
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Suspension: &platformv1alpha1.SuspensionPolicy{
				ResumeStrategy: platformv1alpha1.ResumeStrategyOnActivity,
				DesiredState:   platformv1alpha1.SuspensionDesiredActive,
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Phase:          platformv1alpha1.LeasePhaseSuspended,
			LastActivityAt: &last,
			Suspension: &platformv1alpha1.SuspensionStatus{
				SuspendedAt: &suspendedAt,
				Trigger:     platformv1alpha1.SuspensionTriggerIdleAfter,
				Workloads:   []platformv1alpha1.SuspendedWorkload{{Name: "web", UID: "u1", Replicas: 1}},
			},
		},
	}
	got := DecideHibernation(leaseObj, now.Add(time.Minute))
	if got.Action != HibernationResume {
		t.Fatalf("OnActivity should resume after heartbeat, got %+v", got)
	}
}

func TestValidateSuspension(t *testing.T) {
	t.Parallel()
	if err := ValidateSuspension(nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSuspension(&platformv1alpha1.SuspensionPolicy{
		IdleAfter: &metav1.Duration{Duration: 0},
	}); err == nil {
		t.Fatal("expected idleAfter error")
	}
	if err := ValidateSuspension(&platformv1alpha1.SuspensionPolicy{
		IdleAfter: &metav1.Duration{Duration: time.Minute},
	}); err != nil {
		t.Fatal(err)
	}
}
