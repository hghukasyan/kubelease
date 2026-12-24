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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/metrics"
	"github.com/hghukasyan/kubelease/internal/resources"
	"github.com/hghukasyan/kubelease/internal/template"
)

type templateResolveOutcome struct {
	Result  ctrl.Result
	Stop    bool
	Message string
	Reason  string
	Err     error
}

func (r *EnvironmentLeaseReconciler) resolveTemplateForLease(
	ctx context.Context,
	leaseObj *platformv1alpha1.EnvironmentLease,
) templateResolveOutcome {
	if leaseObj.Spec.TemplateRef == nil || leaseObj.Spec.TemplateRef.Name == "" {
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, metav1.ConditionTrue,
			platformv1alpha1.ReasonNoTemplate, "Lease does not reference a template")
		return templateResolveOutcome{}
	}

	provisioned := leaseObj.Status.Namespace != ""
	snap := leaseObj.Status.ResolvedTemplate

	tmpl, err := r.fetchTemplate(ctx, leaseObj.Spec.TemplateRef.Name)
	if err != nil {
		if apierrors.IsNotFound(err) {
			if snap != nil {
				template.ApplySnapshot(leaseObj)
				lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, metav1.ConditionTrue,
					platformv1alpha1.ReasonTemplateResolved, "Using frozen snapshot; live template is missing")
				lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
					platformv1alpha1.ReasonTemplateNotFound, fmt.Sprintf("EnvironmentTemplate %q not found; snapshot retained", leaseObj.Spec.TemplateRef.Name))
				metrics.TemplateResolutionsTotal.WithLabelValues("snapshot").Inc()
				return templateResolveOutcome{}
			}
			metrics.TemplateRejectionsTotal.WithLabelValues("not_found").Inc()
			return templateResolveOutcome{
				Stop:    true,
				Reason:  platformv1alpha1.ReasonTemplateNotFound,
				Message: fmt.Sprintf("EnvironmentTemplate %q not found", leaseObj.Spec.TemplateRef.Name),
				Result:  ctrl.Result{RequeueAfter: targetUnavailableAfter},
			}
		}
		return templateResolveOutcome{Stop: true, Reason: platformv1alpha1.ReasonTemplateInvalid, Message: err.Error()}
	}

	if snap != nil {
		if snap.TemplateUID != "" && string(tmpl.UID) != snap.TemplateUID {
			if !provisioned {
				metrics.TemplateRejectionsTotal.WithLabelValues("uid_mismatch").Inc()
				return templateResolveOutcome{
					Stop:    true,
					Reason:  platformv1alpha1.ReasonTemplateUIDMismatch,
					Message: fmt.Sprintf("template %q UID %s does not match snapshot UID %s", tmpl.Name, tmpl.UID, snap.TemplateUID),
				}
			}
			template.ApplySnapshot(leaseObj)
			lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, metav1.ConditionTrue,
				platformv1alpha1.ReasonTemplateResolved, "Using frozen snapshot after template recreation")
			lease.SetCondition(leaseObj, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue,
				platformv1alpha1.ReasonTemplateUIDMismatch, "Live template UID differs from snapshot; provisioned configuration is unchanged")
			metrics.TemplateResolutionsTotal.WithLabelValues("snapshot").Inc()
			return templateResolveOutcome{}
		}
		template.ApplySnapshot(leaseObj)
		lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, metav1.ConditionTrue,
			platformv1alpha1.ReasonTemplateResolved, fmt.Sprintf("Resolved from snapshot hash %s", snap.ConfigHash))
		metrics.TemplateResolutionsTotal.WithLabelValues("snapshot").Inc()
		return templateResolveOutcome{}
	}

	resolved, resolveErr := template.Resolve(template.Input{
		Lease:    leaseObj,
		Template: tmpl,
		Now:      r.now(),
	})
	if resolveErr != nil {
		reason := platformv1alpha1.ReasonTemplateInvalid
		switch template.Reason(resolveErr) {
		case "TemplateAccessDenied":
			reason = platformv1alpha1.ReasonTemplateAccessDenied
			metrics.TemplateRejectionsTotal.WithLabelValues("access_denied").Inc()
		case "OverrideRejected":
			reason = platformv1alpha1.ReasonOverrideRejected
			metrics.TemplateRejectionsTotal.WithLabelValues("override").Inc()
		case "TemplateSnapshotTooLarge":
			reason = platformv1alpha1.ReasonTemplateSnapshotTooLarge
			metrics.TemplateRejectionsTotal.WithLabelValues("oversized").Inc()
		default:
			metrics.TemplateRejectionsTotal.WithLabelValues("invalid").Inc()
		}
		return templateResolveOutcome{Stop: true, Reason: reason, Message: resolveErr.Error()}
	}

	leaseObj.Status.ResolvedTemplate = resolved.Snapshot
	template.ApplySnapshot(leaseObj)
	if err := resources.ValidateNamespaceSpec(leaseObj.Spec.Namespace); err != nil {
		metrics.TemplateRejectionsTotal.WithLabelValues("invalid").Inc()
		return templateResolveOutcome{Stop: true, Reason: platformv1alpha1.ReasonTemplateInvalid, Message: err.Error()}
	}

	// Persist the snapshot before provisioning so a crash cannot re-resolve
	// against a newer template generation.
	if err := r.Status().Update(ctx, leaseObj); err != nil {
		return templateResolveOutcome{Err: fmt.Errorf("persist template snapshot: %w", err)}
	}
	status := leaseObj.Status
	if err := r.Get(ctx, types.NamespacedName{Name: leaseObj.Name}, leaseObj); err != nil {
		return templateResolveOutcome{Err: fmt.Errorf("reload lease after template snapshot: %w", err)}
	}
	leaseObj.Status = status
	template.ApplySnapshot(leaseObj)

	lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, metav1.ConditionTrue,
		platformv1alpha1.ReasonTemplateResolved, fmt.Sprintf("Template %s generation %d hash %s", tmpl.Name, tmpl.Generation, resolved.ConfigHash))
	metrics.TemplateResolutionsTotal.WithLabelValues("fresh").Inc()
	return templateResolveOutcome{}
}

func (r *EnvironmentLeaseReconciler) fetchTemplate(ctx context.Context, name string) (*platformv1alpha1.EnvironmentTemplate, error) {
	tmpl := &platformv1alpha1.EnvironmentTemplate{}
	if err := r.Get(ctx, types.NamespacedName{Name: name}, tmpl); err != nil {
		return nil, err
	}
	return tmpl, nil
}

func (r *EnvironmentLeaseReconciler) reapplyResolvedSpec(leaseObj *platformv1alpha1.EnvironmentLease) {
	if leaseObj != nil && leaseObj.Status.ResolvedTemplate != nil {
		template.ApplySnapshot(leaseObj)
	}
}

func markTemplateFailure(leaseObj *platformv1alpha1.EnvironmentLease, reason, message string) {
	lease.MarkFailed(leaseObj, reason, message)
	status := metav1.ConditionFalse
	condReason := reason
	lease.SetCondition(leaseObj, platformv1alpha1.ConditionTemplateResolved, status, condReason, message)
}

func (r *EnvironmentLeaseReconciler) applyTemplateResolution(
	ctx context.Context,
	leaseObj *platformv1alpha1.EnvironmentLease,
	before platformv1alpha1.EnvironmentLeaseStatus,
) (bool, ctrl.Result, error) {
	outcome := r.resolveTemplateForLease(ctx, leaseObj)
	if outcome.Err != nil {
		return true, ctrl.Result{}, outcome.Err
	}
	if outcome.Stop {
		markTemplateFailure(leaseObj, outcome.Reason, outcome.Message)
		lease.EnsureObservedGeneration(leaseObj)
		if err := r.patchStatusIfChanged(ctx, leaseObj, before); err != nil {
			return true, ctrl.Result{}, err
		}
		metrics.ProvisionFailuresTotal.Inc()
		return true, outcome.Result, nil
	}
	r.reapplyResolvedSpec(leaseObj)
	return false, ctrl.Result{}, nil
}
