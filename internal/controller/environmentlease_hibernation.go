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
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/metrics"
	"github.com/hghukasyan/kubelease/internal/remote"
	"github.com/hghukasyan/kubelease/internal/suspension"
)

const (
	eventLeaseSuspending = "LeaseSuspending"
	eventLeaseSuspended  = "LeaseSuspended"
	eventLeaseResuming   = "LeaseResuming"
	eventLeaseResumed    = "LeaseResumed"
	eventSuspendBlocked  = "LeaseSuspendBlocked"

	hibernateContinueAfter = 2 * time.Second
	suspendedDriftRequeue  = 30 * time.Second
)

// reconcileHibernation runs after Namespace provisioning. handled=true means
// the caller must not overwrite hibernation phases with MarkReady.
func (r *EnvironmentLeaseReconciler) reconcileHibernation(
	ctx context.Context,
	sess *remote.TargetSession,
	leaseObj *platformv1alpha1.EnvironmentLease,
	previousPhase platformv1alpha1.LeasePhase,
	idleTTL time.Duration,
) (bool, ctrl.Result, error) {
	decision := lease.DecideHibernation(leaseObj, r.now())
	switch decision.Action {
	case lease.HibernationNone:
		return false, ctrl.Result{}, nil
	case lease.HibernationHold:
		return r.holdSuspended(ctx, sess, leaseObj)
	case lease.HibernationResume:
		return r.beginResume(ctx, sess, leaseObj, idleTTL)
	case lease.HibernationSuspend:
		return r.continueSuspend(ctx, sess, leaseObj, decision.Trigger, previousPhase)
	case lease.HibernationContinue:
		if leaseObj.Status.Phase == platformv1alpha1.LeasePhaseResuming {
			return r.continueResume(ctx, sess, leaseObj, idleTTL)
		}
		return r.continueSuspend(ctx, sess, leaseObj, decision.Trigger, previousPhase)
	default:
		return false, ctrl.Result{}, nil
	}
}

func (r *EnvironmentLeaseReconciler) continueSuspend(
	ctx context.Context,
	sess *remote.TargetSession,
	leaseObj *platformv1alpha1.EnvironmentLease,
	trigger platformv1alpha1.SuspensionTrigger,
	previousPhase platformv1alpha1.LeasePhase,
) (bool, ctrl.Result, error) {
	ns := leaseObj.Status.Namespace
	inv, err := suspension.LoadInventory(ctx, sess.Client, ns)
	if err != nil {
		metrics.SuspensionFailuresTotal.Inc()
		lease.MarkSuspensionBlocked(leaseObj, platformv1alpha1.ReasonSuspensionFailed, err.Error())
		return true, ctrl.Result{RequeueAfter: targetUnavailableAfter}, err
	}

	var selector *metav1.LabelSelector
	if leaseObj.Spec.Suspension != nil {
		selector = leaseObj.Spec.Suspension.WorkloadSelector
	}

	// Crash recovery: snapshot already persisted — do not rebuild replica counts
	// from live objects that may already be scaled to zero.
	if leaseObj.Status.Suspension == nil || len(leaseObj.Status.Suspension.Workloads) == 0 {
		plan, planErr := suspension.BuildPlan(inv, selector)
		if planErr != nil {
			reason := platformv1alpha1.ReasonSuspensionBlocked
			if be, ok := planErr.(*suspension.BlockError); ok {
				reason = be.Reason
			}
			if leaseObj.Status.Suspension == nil {
				leaseObj.Status.Suspension = &platformv1alpha1.SuspensionStatus{}
			}
			leaseObj.Status.Suspension.Message = planErr.Error()
			expiring := previousPhase == platformv1alpha1.LeasePhaseExpiring || lease.IsExpiringWindow(leaseObj, r.now())
			lease.MarkReady(leaseObj, expiring)
			lease.MarkSuspensionBlocked(leaseObj, reason, planErr.Error())
			metrics.SuspensionFailuresTotal.Inc()
			if r.Recorder != nil {
				r.Recorder.Event(leaseObj, corev1.EventTypeWarning, eventSuspendBlocked, planErr.Error())
			}
			return true, ctrl.Result{RequeueAfter: suspendedDriftRequeue}, nil
		}
		if trigger == "" {
			trigger = platformv1alpha1.SuspensionTriggerDesiredState
		}
		now := metav1.NewTime(r.now())
		workloads := suspension.SnapshotWorkloads(plan, nil)
		sum := suspension.SumEstimates(workloads)
		leaseObj.Status.Suspension = &platformv1alpha1.SuspensionStatus{
			StartedAt:               &now,
			Trigger:                 trigger,
			Workloads:               workloads,
			EstimatedReleasedCPU:    quantityOrEmpty(sum.CPU.String(), sum.CPU.IsZero()),
			EstimatedReleasedMemory: quantityOrEmpty(sum.Memory.String(), sum.Memory.IsZero()),
		}
		lease.MarkSuspending(leaseObj, "Persisted replica snapshot; scaling eligible Deployments to zero")
		if err := r.persistLeaseStatus(ctx, leaseObj); err != nil {
			return true, ctrl.Result{}, fmt.Errorf("persist suspension snapshot: %w", err)
		}
		if r.Recorder != nil && previousPhase != platformv1alpha1.LeasePhaseSuspending {
			r.Recorder.Event(leaseObj, corev1.EventTypeNormal, eventLeaseSuspending, "Suspending eligible Deployments")
		}
	}

	var skipped []string
	for _, snap := range leaseObj.Status.Suspension.Workloads {
		res, scaleErr := suspension.ScaleToZero(ctx, sess.Client, ns, snap)
		if scaleErr != nil {
			metrics.SuspensionFailuresTotal.Inc()
			lease.MarkSuspending(leaseObj, scaleErr.Error())
			lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
				platformv1alpha1.ReasonSuspensionFailed, scaleErr.Error())
			return true, ctrl.Result{RequeueAfter: hibernateContinueAfter}, scaleErr
		}
		if res.Skipped {
			skipped = append(skipped, res.Message)
		}
	}

	if err := r.suspendReservation(ctx, leaseObj); err != nil {
		return true, ctrl.Result{}, fmt.Errorf("release suspended reservation resources: %w", err)
	}

	now := metav1.NewTime(r.now())
	if leaseObj.Status.Suspension.StartedAt != nil {
		metrics.SuspensionDuration.Observe(r.now().Sub(leaseObj.Status.Suspension.StartedAt.Time).Seconds())
	}
	leaseObj.Status.Suspension.SuspendedAt = &now
	if len(skipped) > 0 {
		leaseObj.Status.Suspension.Message = strings.Join(skipped, "; ")
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
			platformv1alpha1.ReasonWorkloadMissing, leaseObj.Status.Suspension.Message)
	} else {
		leaseObj.Status.Suspension.Message = ""
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionFalse,
			platformv1alpha1.ReasonEnvironmentSuspended, "Healthy")
	}
	msg := "Eligible Deployments scaled to zero; PVCs, Secrets, and configuration preserved"
	lease.MarkSuspended(leaseObj, lease.IsExpiringWindow(leaseObj, r.now()), msg)
	if previousPhase != platformv1alpha1.LeasePhaseSuspended {
		metrics.SuspensionsTotal.Inc()
	}
	if r.Recorder != nil {
		r.Recorder.Event(leaseObj, corev1.EventTypeNormal, eventLeaseSuspended, msg)
	}
	return true, r.hibernationSchedule(leaseObj, sess), nil
}

func (r *EnvironmentLeaseReconciler) holdSuspended(
	ctx context.Context,
	sess *remote.TargetSession,
	leaseObj *platformv1alpha1.EnvironmentLease,
) (bool, ctrl.Result, error) {
	msg := "Environment is suspended"
	if leaseObj.Status.Suspension != nil && leaseObj.Status.Suspension.Message != "" {
		msg = leaseObj.Status.Suspension.Message
	}
	if leaseObj.Status.Suspension != nil {
		drifted, err := suspension.DriftedFromZero(ctx, sess.Client, leaseObj.Status.Namespace, leaseObj.Status.Suspension.Workloads)
		if err != nil {
			return true, ctrl.Result{}, err
		}
		if len(drifted) > 0 {
			msg = fmt.Sprintf("suspended Deployments were scaled externally: %s", strings.Join(drifted, ", "))
			leaseObj.Status.Suspension.Message = msg
			lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
				platformv1alpha1.ReasonSuspensionDrift, msg)
		}
	}
	lease.MarkSuspended(leaseObj, lease.IsExpiringWindow(leaseObj, r.now()), msg)
	return true, r.hibernationSchedule(leaseObj, sess), nil
}

func (r *EnvironmentLeaseReconciler) beginResume(
	ctx context.Context,
	sess *remote.TargetSession,
	leaseObj *platformv1alpha1.EnvironmentLease,
	idleTTL time.Duration,
) (bool, ctrl.Result, error) {
	if leaseObj.Status.Suspension == nil || len(leaseObj.Status.Suspension.Workloads) == 0 {
		return r.finishResume(leaseObj, idleTTL, nil)
	}
	if err := r.revalidateResumeCapacity(ctx, leaseObj); err != nil {
		metrics.ResumeFailuresTotal.Inc()
		msg := err.Error()
		lease.MarkSuspended(leaseObj, lease.IsExpiringWindow(leaseObj, r.now()), msg)
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
			platformv1alpha1.ReasonResumeCapacityInsufficient, msg)
		if r.Recorder != nil {
			r.Recorder.Event(leaseObj, corev1.EventTypeWarning, eventLeaseResuming, msg)
		}
		return true, ctrl.Result{RequeueAfter: suspendedDriftRequeue}, nil
	}
	if leaseObj.Status.Phase != platformv1alpha1.LeasePhaseResuming {
		now := metav1.NewTime(r.now())
		leaseObj.Status.Suspension.StartedAt = &now
		lease.MarkResuming(leaseObj, "Restoring snapshotted Deployment replicas")
		if err := r.persistLeaseStatus(ctx, leaseObj); err != nil {
			return true, ctrl.Result{}, fmt.Errorf("persist resuming phase: %w", err)
		}
		if r.Recorder != nil {
			r.Recorder.Event(leaseObj, corev1.EventTypeNormal, eventLeaseResuming, "Resuming suspended Deployments")
		}
	}
	return r.continueResume(ctx, sess, leaseObj, idleTTL)
}

func (r *EnvironmentLeaseReconciler) continueResume(
	ctx context.Context,
	sess *remote.TargetSession,
	leaseObj *platformv1alpha1.EnvironmentLease,
	idleTTL time.Duration,
) (bool, ctrl.Result, error) {
	var skipped []string
	if leaseObj.Status.Suspension != nil {
		for _, snap := range leaseObj.Status.Suspension.Workloads {
			res, err := suspension.RestoreReplicas(ctx, sess.Client, leaseObj.Status.Namespace, snap)
			if err != nil {
				metrics.ResumeFailuresTotal.Inc()
				lease.MarkResuming(leaseObj, err.Error())
				lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
					platformv1alpha1.ReasonResumeFailed, err.Error())
				return true, ctrl.Result{RequeueAfter: hibernateContinueAfter}, err
			}
			if res.Skipped {
				skipped = append(skipped, res.Message)
			}
		}
	}
	return r.finishResume(leaseObj, idleTTL, skipped)
}

func (r *EnvironmentLeaseReconciler) finishResume(
	leaseObj *platformv1alpha1.EnvironmentLease,
	idleTTL time.Duration,
	skipped []string,
) (bool, ctrl.Result, error) {
	if leaseObj.Status.Suspension != nil && leaseObj.Status.Suspension.StartedAt != nil {
		metrics.ResumeDuration.Observe(r.now().Sub(leaseObj.Status.Suspension.StartedAt.Time).Seconds())
	}
	metrics.ResumesTotal.Inc()
	now := r.now()
	// Never rewind lastActivityAt: CreatedAt comes from the API server clock,
	// which may be ahead of a test clock. Rewinding looks like stale activity
	// and aborts the status patch, leaving the lease stuck in Resuming.
	if leaseObj.Status.LastActivityAt == nil || now.After(leaseObj.Status.LastActivityAt.Time) {
		t := metav1.NewTime(now)
		leaseObj.Status.LastActivityAt = &t
	}
	lease.SyncExpirationStatus(leaseObj, idleTTL, now)
	leaseObj.Status.Suspension = nil
	if len(skipped) > 0 {
		msg := strings.Join(skipped, "; ")
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
			platformv1alpha1.ReasonWorkloadUIDMismatch, msg)
	}
	if r.Recorder != nil {
		r.Recorder.Event(leaseObj, corev1.EventTypeNormal, eventLeaseResumed, "Environment resumed")
	}
	return false, ctrl.Result{}, nil
}

func (r *EnvironmentLeaseReconciler) persistLeaseStatus(ctx context.Context, leaseObj *platformv1alpha1.EnvironmentLease) error {
	effective := leaseObj.Status.Effective
	cluster := leaseObj.Status.Cluster
	ns := leaseObj.Status.Namespace
	nsUID := leaseObj.Status.NamespaceUID
	placementStatus := leaseObj.Status.Placement
	reservation := leaseObj.Status.Reservation
	if err := r.Status().Update(ctx, leaseObj); err != nil {
		return err
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(leaseObj), leaseObj); err != nil {
		return err
	}
	r.reapplyResolvedSpec(leaseObj)
	leaseObj.Status.Effective = effective
	if cluster != nil {
		c := *cluster
		leaseObj.Status.Cluster = &c
	}
	leaseObj.Status.Namespace = ns
	leaseObj.Status.NamespaceUID = nsUID
	leaseObj.Status.Placement = placementStatus
	leaseObj.Status.Reservation = reservation
	return nil
}

func (r *EnvironmentLeaseReconciler) hibernationSchedule(
	leaseObj *platformv1alpha1.EnvironmentLease,
	sess *remote.TargetSession,
) ctrl.Result {
	deadline := lease.EffectiveDeadline(leaseObj)
	until := suspendedDriftRequeue
	if deadline != nil {
		until = lease.NextReconcileAfter(
			r.now(),
			*deadline,
			lease.WarningDurations(leaseObj.Spec.Warnings),
			leaseObj.Status.WarningsDelivered,
		)
		if until == 0 || until > suspendedDriftRequeue {
			until = suspendedDriftRequeue
		}
	}
	if sess != nil && !sess.Local && until > remoteDriftRequeue {
		until = remoteDriftRequeue
	}
	return ctrl.Result{RequeueAfter: until}
}

func quantityOrEmpty(s string, zero bool) string {
	if zero {
		return ""
	}
	return s
}
