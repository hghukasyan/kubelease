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
	"fmt"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// BlockError is a safety refusal. Callers must not scale any workload.
type BlockError struct {
	Reason  string
	Message string
}

func (e *BlockError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Inventory is the namespaced workload set inspected before suspension.
type Inventory struct {
	Deployments  []appsv1.Deployment
	StatefulSets []appsv1.StatefulSet
	DaemonSets   []appsv1.DaemonSet
	Jobs         []batchv1.Job
	CronJobs     []batchv1.CronJob
	HPAs         []autoscalingv2.HorizontalPodAutoscaler
}

// Plan is the set of Deployments that may be scaled after safety checks pass.
type Plan struct {
	Deployments []appsv1.Deployment
}

// OptedIn reports whether a Deployment carries the hibernation opt-in annotation.
func OptedIn(annotations map[string]string) bool {
	return annotations[platformv1alpha1.AnnotationSuspendOptIn] == platformv1alpha1.AnnotationSuspendOptInValue
}

// BuildPlan selects eligible Deployments and refuses unsafe suspension.
func BuildPlan(inv Inventory, selector *metav1.LabelSelector) (Plan, error) {
	unsupported := optedInUnsupported(inv)
	if len(unsupported) > 0 {
		return Plan{}, &BlockError{
			Reason: platformv1alpha1.ReasonSuspensionBlocked,
			Message: fmt.Sprintf(
				"refusing suspension: unsupported opted-in workloads will not be modified: %s",
				strings.Join(unsupported, ", "),
			),
		}
	}

	sel := labels.Everything()
	if selector != nil {
		var err error
		sel, err = metav1.LabelSelectorAsSelector(selector)
		if err != nil {
			return Plan{}, &BlockError{
				Reason:  platformv1alpha1.ReasonInvalidConfiguration,
				Message: fmt.Sprintf("invalid suspension.workloadSelector: %v", err),
			}
		}
	}

	hpaTargets := hpaDeploymentTargets(inv.HPAs)
	var eligible []appsv1.Deployment
	var conflicts []string

	for i := range inv.Deployments {
		d := inv.Deployments[i]
		if !OptedIn(d.Annotations) {
			continue
		}
		if !sel.Matches(labels.Set(d.Labels)) {
			continue
		}
		if reasons := deploymentConflicts(&d, hpaTargets); len(reasons) > 0 {
			conflicts = append(conflicts, fmt.Sprintf("Deployment/%s (%s)", d.Name, strings.Join(reasons, "; ")))
			continue
		}
		eligible = append(eligible, d)
	}

	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		return Plan{}, &BlockError{
			Reason:  platformv1alpha1.ReasonSuspensionBlocked,
			Message: "refusing suspension: " + strings.Join(conflicts, ", "),
		}
	}
	if len(eligible) == 0 {
		return Plan{}, &BlockError{
			Reason:  platformv1alpha1.ReasonNoEligibleWorkloads,
			Message: "refusing suspension: no Deployments with annotation kubelease.io/suspend=true matched the eligibility rules",
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].Name < eligible[j].Name })
	return Plan{Deployments: eligible}, nil
}

func deploymentConflicts(d *appsv1.Deployment, hpaTargets map[string]struct{}) []string {
	var reasons []string
	if len(d.OwnerReferences) > 0 {
		owner := d.OwnerReferences[0]
		reasons = append(reasons, fmt.Sprintf("owned by %s/%s", owner.Kind, owner.Name))
	}
	if _, ok := hpaTargets[d.Name]; ok {
		reasons = append(reasons, "HorizontalPodAutoscaler targets this Deployment")
	}
	if g := gitOpsOwner(d.Labels, d.Annotations); g != "" {
		reasons = append(reasons, g)
	}
	return reasons
}

func hpaDeploymentTargets(hpas []autoscalingv2.HorizontalPodAutoscaler) map[string]struct{} {
	out := map[string]struct{}{}
	for i := range hpas {
		ref := hpas[i].Spec.ScaleTargetRef
		if ref.Kind == "Deployment" && ref.Name != "" {
			out[ref.Name] = struct{}{}
		}
	}
	return out
}

func gitOpsOwner(lbls, anns map[string]string) string {
	checks := []struct {
		key, where, owner string
	}{
		{"argocd.argoproj.io/tracking-id", "annotation", "Argo CD"},
		{"argocd.argoproj.io/instance", "label", "Argo CD"},
		{"kustomize.toolkit.fluxcd.io/name", "label", "Flux Kustomization"},
		{"helm.toolkit.fluxcd.io/name", "label", "Flux HelmRelease"},
	}
	for _, c := range checks {
		src := anns
		if c.where == "label" {
			src = lbls
		}
		if src[c.key] != "" {
			return fmt.Sprintf("GitOps ownership detected (%s via %s %s)", c.owner, c.where, c.key)
		}
	}
	if lbls["app.kubernetes.io/managed-by"] == "Helm" && (anns["meta.helm.sh/release-name"] != "" || lbls["app.kubernetes.io/instance"] != "") {
		// Helm alone does not continuously reconcile replicas; GitOps Helm does
		// via the Flux/Argo keys above. Do not block on Helm release metadata.
		return ""
	}
	return ""
}

func optedInUnsupported(inv Inventory) []string {
	var out []string
	for i := range inv.StatefulSets {
		if OptedIn(inv.StatefulSets[i].Annotations) {
			out = append(out, "StatefulSet/"+inv.StatefulSets[i].Name)
		}
	}
	for i := range inv.DaemonSets {
		if OptedIn(inv.DaemonSets[i].Annotations) {
			out = append(out, "DaemonSet/"+inv.DaemonSets[i].Name)
		}
	}
	for i := range inv.Jobs {
		if OptedIn(inv.Jobs[i].Annotations) {
			out = append(out, "Job/"+inv.Jobs[i].Name)
		}
	}
	for i := range inv.CronJobs {
		if OptedIn(inv.CronJobs[i].Annotations) {
			out = append(out, "CronJob/"+inv.CronJobs[i].Name)
		}
	}
	sort.Strings(out)
	return out
}

// EffectiveReplicas returns spec.replicas, defaulting nil to 1.
func EffectiveReplicas(d *appsv1.Deployment) int32 {
	if d.Spec.Replicas == nil {
		return 1
	}
	return *d.Spec.Replicas
}
