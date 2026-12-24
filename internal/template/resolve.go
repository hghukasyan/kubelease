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

package template

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

const defaultGenerateName = "preview-"

// Input is the typed resolution request. Policy is applied by the caller after
// this engine returns a merged lease spec so policy remains authoritative.
type Input struct {
	Lease    *platformv1alpha1.EnvironmentLease
	Template *platformv1alpha1.EnvironmentTemplate
	Now      time.Time
}

// Result is the deterministic merge of controller defaults, template defaults,
// and permitted lease overrides. Policy is not applied here.
type Result struct {
	Spec       platformv1alpha1.EnvironmentLeaseSpec
	ConfigHash string
	Snapshot   *platformv1alpha1.ResolvedTemplateStatus
}

// Resolve merges configuration in order:
//  1. controller defaults
//  2. template defaults
//  3. explicitly permitted lease overrides
//
// Unset pointer fields stay distinct from explicit zero values. The returned
// spec is suitable for policy.Resolve.
func Resolve(in Input) (Result, error) {
	if in.Lease == nil {
		return Result{}, Errors{fieldErrorf("spec", "lease is required")}
	}
	if in.Template == nil {
		return Result{}, FieldError{Field: "spec.templateRef", Message: "template not found"}
	}
	if err := ValidateTemplate(in.Template); err != nil {
		return Result{}, err
	}
	if err := Authorize(in.Lease, in.Template); err != nil {
		return Result{}, err
	}

	allowed := allowedOverrides(in.Template)
	if err := rejectDisallowedOverrides(in.Lease.Spec, allowed); err != nil {
		return Result{}, err
	}

	spec := controllerDefaults()
	applyTemplate(&spec, in.Template.Spec)
	if err := applyLeaseOverrides(&spec, in.Lease.Spec, allowed); err != nil {
		return Result{}, err
	}
	if spec.Namespace.Name == "" && spec.Namespace.GenerateName == "" {
		spec.Namespace.GenerateName = defaultGenerateName
	}
	if spec.MaxTTL == nil && spec.TTL != nil {
		d := *spec.TTL
		spec.MaxTTL = &d
	}
	if spec.TTL != nil && spec.MaxTTL != nil && spec.MaxTTL.Duration < spec.TTL.Duration {
		return Result{}, FieldError{Field: "spec.maxTTL", Message: fmt.Sprintf("maxTTL (%s) must be >= ttl (%s)", spec.MaxTTL.Duration, spec.TTL.Duration)}
	}
	if in.Template.Spec.MaxTTL != nil && spec.TTL != nil && spec.TTL.Duration > in.Template.Spec.MaxTTL.Duration {
		return Result{}, FieldError{Field: "spec.ttl", Message: fmt.Sprintf("ttl %s exceeds template maxTTL %s", spec.TTL.Duration, in.Template.Spec.MaxTTL.Duration)}
	}
	if in.Template.Spec.MaxTTL != nil && spec.MaxTTL != nil && spec.MaxTTL.Duration > in.Template.Spec.MaxTTL.Duration {
		return Result{}, FieldError{Field: "spec.maxTTL", Message: fmt.Sprintf("maxTTL %s exceeds template maxTTL %s", spec.MaxTTL.Duration, in.Template.Spec.MaxTTL.Duration)}
	}

	hash, err := HashSpec(spec)
	if err != nil {
		return Result{}, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return Result{}, err
	}
	if len(raw) > platformv1alpha1.MaxTemplateSnapshotBytes {
		return Result{}, FieldError{Field: "status.resolvedTemplate", Message: fmt.Sprintf("resolved snapshot size %d exceeds limit %d", len(raw), platformv1alpha1.MaxTemplateSnapshotBytes)}
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	policyName := ""
	if spec.PolicyRef != nil {
		policyName = spec.PolicyRef.Name
	}
	snap := &platformv1alpha1.ResolvedTemplateStatus{
		TemplateName:       in.Template.Name,
		TemplateUID:        string(in.Template.UID),
		TemplateGeneration: in.Template.Generation,
		ConfigHash:         hash,
		ResolvedAt:         metav1.NewTime(now.UTC()),
		PolicyName:         policyName,
		Spec:               spec,
	}
	return Result{Spec: spec, ConfigHash: hash, Snapshot: snap}, nil
}

func controllerDefaults() platformv1alpha1.EnvironmentLeaseSpec {
	renewable := true
	return platformv1alpha1.EnvironmentLeaseSpec{
		Renewable: &renewable,
		CleanupPolicy: &platformv1alpha1.CleanupPolicy{
			Mode: platformv1alpha1.CleanupModeRequireRemoteCleanup,
		},
	}
}

func allowedOverrides(tmpl *platformv1alpha1.EnvironmentTemplate) map[string]struct{} {
	list := tmpl.Spec.AllowedOverrides
	if list == nil {
		list = DefaultAllowedOverrides
	}
	out := make(map[string]struct{}, len(list))
	for _, o := range list {
		out[o] = struct{}{}
	}
	return out
}

func applyTemplate(dst *platformv1alpha1.EnvironmentLeaseSpec, src platformv1alpha1.EnvironmentTemplateSpec) {
	if src.TTL != nil {
		d := *src.TTL
		dst.TTL = &d
	}
	if src.MaxTTL != nil {
		d := *src.MaxTTL
		dst.MaxTTL = &d
	}
	if src.IdleTTL != nil {
		d := *src.IdleTTL
		dst.IdleTTL = &d
	}
	if src.Renewable != nil {
		v := *src.Renewable
		dst.Renewable = &v
	}
	if len(src.Warnings) > 0 {
		dst.Warnings = append([]metav1.Duration{}, src.Warnings...)
	}
	if src.Suspension != nil {
		dst.Suspension = src.Suspension.DeepCopy()
	}
	dst.Namespace = copyNamespace(src.Namespace)
	if src.Quota != nil {
		dst.Quota = src.Quota.DeepCopy()
	}
	if src.Limits != nil {
		dst.Limits = src.Limits.DeepCopy()
	}
	if src.NetworkPolicy != nil && src.NetworkPolicy.DefaultDeny != nil {
		dst.NetworkPolicy = &platformv1alpha1.NetworkPolicySpec{DefaultDeny: *src.NetworkPolicy.DefaultDeny}
	}
	if src.Placement != nil {
		dst.Placement = src.Placement.DeepCopy()
	}
	if src.ClusterRef != nil {
		ref := *src.ClusterRef
		dst.ClusterRef = &ref
	}
	if src.PolicyRef != nil {
		ref := *src.PolicyRef
		dst.PolicyRef = &ref
	}
	if src.CleanupPolicy != nil {
		dst.CleanupPolicy = src.CleanupPolicy.DeepCopy()
	}
}

func applyLeaseOverrides(dst *platformv1alpha1.EnvironmentLeaseSpec, lease platformv1alpha1.EnvironmentLeaseSpec, allowed map[string]struct{}) error {
	if lease.TTL != nil {
		d := *lease.TTL
		dst.TTL = &d
	}
	if lease.MaxTTL != nil {
		d := *lease.MaxTTL
		dst.MaxTTL = &d
	}
	if lease.IdleTTL != nil {
		d := *lease.IdleTTL
		dst.IdleTTL = &d
	}
	if lease.Renewable != nil {
		v := *lease.Renewable
		dst.Renewable = &v
	}
	if len(lease.Warnings) > 0 {
		dst.Warnings = append([]metav1.Duration{}, lease.Warnings...)
	}
	if lease.Owner.Name != "" || lease.Owner.Team != "" {
		dst.Owner = lease.Owner
	}
	if lease.Namespace.Name != "" {
		dst.Namespace.Name = lease.Namespace.Name
	}
	if lease.Namespace.GenerateName != "" {
		dst.Namespace.GenerateName = lease.Namespace.GenerateName
	}
	if len(lease.Namespace.Labels) > 0 {
		if dst.Namespace.Labels == nil {
			dst.Namespace.Labels = map[string]string{}
		}
		for k, v := range lease.Namespace.Labels {
			dst.Namespace.Labels[k] = v
		}
	}
	if len(lease.Namespace.Annotations) > 0 {
		if dst.Namespace.Annotations == nil {
			dst.Namespace.Annotations = map[string]string{}
		}
		for k, v := range lease.Namespace.Annotations {
			dst.Namespace.Annotations[k] = v
		}
	}
	if lease.Quota != nil {
		dst.Quota = lease.Quota.DeepCopy()
	}
	if lease.Limits != nil {
		dst.Limits = lease.Limits.DeepCopy()
	}
	if lease.NetworkPolicy != nil {
		dst.NetworkPolicy = lease.NetworkPolicy.DeepCopy()
	}
	if lease.Suspension != nil {
		dst.Suspension = mergeSuspension(dst.Suspension, lease.Suspension)
	}
	if lease.ClusterRef != nil {
		ref := *lease.ClusterRef
		dst.ClusterRef = &ref
		dst.Placement = nil
	}
	if lease.Placement != nil {
		dst.Placement = lease.Placement.DeepCopy()
		dst.ClusterRef = nil
	}
	if lease.PolicyRef != nil {
		ref := *lease.PolicyRef
		dst.PolicyRef = &ref
	}
	if lease.CleanupPolicy != nil {
		dst.CleanupPolicy = lease.CleanupPolicy.DeepCopy()
	}
	_ = allowed
	return validateResolvedMaps(dst)
}

func mergeSuspension(base, override *platformv1alpha1.SuspensionPolicy) *platformv1alpha1.SuspensionPolicy {
	if override == nil {
		if base == nil {
			return nil
		}
		return base.DeepCopy()
	}
	out := override.DeepCopy()
	if base == nil {
		return out
	}
	if out.IdleAfter == nil && base.IdleAfter != nil {
		d := *base.IdleAfter
		out.IdleAfter = &d
	}
	if out.ResumeStrategy == "" {
		out.ResumeStrategy = base.ResumeStrategy
	}
	if out.WorkloadSelector == nil && base.WorkloadSelector != nil {
		out.WorkloadSelector = base.WorkloadSelector.DeepCopy()
	}
	return out
}

func rejectDisallowedOverrides(lease platformv1alpha1.EnvironmentLeaseSpec, allowed map[string]struct{}) error {
	var errs Errors
	check := func(field string, set bool) {
		if !set {
			return
		}
		if _, ok := allowed[field]; !ok {
			errs = appendErr(errs, "spec."+field, "override is not permitted by the template")
		}
	}
	check("ttl", lease.TTL != nil)
	check("maxTTL", lease.MaxTTL != nil)
	check("idleTTL", lease.IdleTTL != nil)
	check("renewable", lease.Renewable != nil)
	check("warnings", len(lease.Warnings) > 0)
	check("owner", lease.Owner.Name != "" || lease.Owner.Team != "")
	check("namespace.name", lease.Namespace.Name != "")
	check("namespace.generateName", lease.Namespace.GenerateName != "")
	check("namespace.labels", len(lease.Namespace.Labels) > 0)
	check("namespace.annotations", len(lease.Namespace.Annotations) > 0)
	check("quota", lease.Quota != nil)
	check("limits", lease.Limits != nil)
	check("networkPolicy", lease.NetworkPolicy != nil)
	check("suspension", lease.Suspension != nil)
	check("clusterRef", lease.ClusterRef != nil && lease.ClusterRef.Name != "")
	check("placement", lease.Placement != nil)
	check("policyRef", lease.PolicyRef != nil && lease.PolicyRef.Name != "")
	check("cleanupPolicy", lease.CleanupPolicy != nil)
	if lease.ClusterRef != nil && lease.ClusterRef.Name != "" && lease.Placement != nil {
		errs = appendErr(errs, "spec", "clusterRef and placement are mutually exclusive")
	}
	if errs.Empty() {
		return nil
	}
	return errs
}

func validateResolvedMaps(spec *platformv1alpha1.EnvironmentLeaseSpec) error {
	var errs Errors
	errs = append(errs, validateMap("spec.namespace.labels", spec.Namespace.Labels, reservedLabelKeys, true)...)
	errs = append(errs, validateMap("spec.namespace.annotations", spec.Namespace.Annotations, reservedAnnotationKeys, false)...)
	if errs.Empty() {
		return nil
	}
	return errs
}

func copyNamespace(in platformv1alpha1.NamespaceSpec) platformv1alpha1.NamespaceSpec {
	out := platformv1alpha1.NamespaceSpec{
		GenerateName: in.GenerateName,
		Name:         in.Name,
	}
	if len(in.Labels) > 0 {
		out.Labels = make(map[string]string, len(in.Labels))
		for k, v := range in.Labels {
			out.Labels[k] = v
		}
	}
	if len(in.Annotations) > 0 {
		out.Annotations = make(map[string]string, len(in.Annotations))
		for k, v := range in.Annotations {
			out.Annotations[k] = v
		}
	}
	return out
}

type canonicalSpec struct {
	TTL           *string           `json:"ttl,omitempty"`
	MaxTTL        *string           `json:"maxTTL,omitempty"`
	IdleTTL       *string           `json:"idleTTL,omitempty"`
	Renewable     *bool             `json:"renewable,omitempty"`
	Warnings      []string          `json:"warnings,omitempty"`
	Owner         map[string]string `json:"owner,omitempty"`
	Namespace     canonicalNS       `json:"namespace"`
	Quota         any               `json:"quota,omitempty"`
	Limits        any               `json:"limits,omitempty"`
	NetworkPolicy *bool             `json:"networkPolicy,omitempty"`
	PolicyRef     string            `json:"policyRef,omitempty"`
	ClusterRef    string            `json:"clusterRef,omitempty"`
	Placement     any               `json:"placement,omitempty"`
	CleanupMode   string            `json:"cleanupMode,omitempty"`
	Suspension    any               `json:"suspension,omitempty"`
}

type canonicalNS struct {
	Name         string            `json:"name,omitempty"`
	GenerateName string            `json:"generateName,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
}

// HashSpec returns a stable SHA-256 of the resolved configuration.
func HashSpec(spec platformv1alpha1.EnvironmentLeaseSpec) (string, error) {
	c := canonicalSpec{
		Renewable: spec.Renewable,
		Namespace: canonicalNS{
			Name:         spec.Namespace.Name,
			GenerateName: spec.Namespace.GenerateName,
			Labels:       sortedCopy(spec.Namespace.Labels),
			Annotations:  sortedCopy(spec.Namespace.Annotations),
		},
		Quota:  spec.Quota,
		Limits: spec.Limits,
	}
	if spec.TTL != nil {
		s := spec.TTL.Duration.String()
		c.TTL = &s
	}
	if spec.MaxTTL != nil {
		s := spec.MaxTTL.Duration.String()
		c.MaxTTL = &s
	}
	if spec.IdleTTL != nil {
		s := spec.IdleTTL.Duration.String()
		c.IdleTTL = &s
	}
	if len(spec.Warnings) > 0 {
		ws := make([]string, 0, len(spec.Warnings))
		for _, w := range spec.Warnings {
			ws = append(ws, w.Duration.String())
		}
		sort.Strings(ws)
		c.Warnings = ws
	}
	if spec.Owner.Name != "" || spec.Owner.Team != "" {
		c.Owner = map[string]string{"name": spec.Owner.Name, "team": spec.Owner.Team}
	}
	if spec.NetworkPolicy != nil {
		v := spec.NetworkPolicy.DefaultDeny
		c.NetworkPolicy = &v
	}
	if spec.PolicyRef != nil {
		c.PolicyRef = spec.PolicyRef.Name
	}
	if spec.ClusterRef != nil {
		c.ClusterRef = spec.ClusterRef.Name
	}
	if spec.Placement != nil {
		c.Placement = spec.Placement
	}
	if spec.CleanupPolicy != nil {
		c.CleanupMode = string(spec.CleanupPolicy.Mode)
	}
	if spec.Suspension != nil {
		c.Suspension = spec.Suspension
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func sortedCopy(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ApplySnapshot copies frozen provisioning fields onto a lease working copy
// while preserving live lifecycle controls (TTL renewal, suspend/resume).
func ApplySnapshot(leaseObj *platformv1alpha1.EnvironmentLease) {
	if leaseObj == nil || leaseObj.Status.ResolvedTemplate == nil {
		return
	}
	snap := leaseObj.Status.ResolvedTemplate.Spec
	live := leaseObj.Spec

	leaseObj.Spec.Namespace = copyNamespace(snap.Namespace)
	if live.Namespace.Name != "" {
		leaseObj.Spec.Namespace.Name = live.Namespace.Name
	}
	if snap.Quota != nil {
		leaseObj.Spec.Quota = snap.Quota.DeepCopy()
	}
	if snap.Limits != nil {
		leaseObj.Spec.Limits = snap.Limits.DeepCopy()
	}
	if snap.NetworkPolicy != nil {
		leaseObj.Spec.NetworkPolicy = snap.NetworkPolicy.DeepCopy()
	}
	if snap.PolicyRef != nil && live.PolicyRef == nil {
		ref := *snap.PolicyRef
		leaseObj.Spec.PolicyRef = &ref
	}
	if live.ClusterRef == nil && live.Placement == nil {
		if snap.ClusterRef != nil {
			ref := *snap.ClusterRef
			leaseObj.Spec.ClusterRef = &ref
		}
		if snap.Placement != nil {
			leaseObj.Spec.Placement = snap.Placement.DeepCopy()
		}
	}
	if live.CleanupPolicy == nil && snap.CleanupPolicy != nil {
		leaseObj.Spec.CleanupPolicy = snap.CleanupPolicy.DeepCopy()
	}
	if live.IdleTTL == nil && snap.IdleTTL != nil {
		d := *snap.IdleTTL
		leaseObj.Spec.IdleTTL = &d
	}
	if live.TTL == nil && snap.TTL != nil {
		d := *snap.TTL
		leaseObj.Spec.TTL = &d
	}
	if live.MaxTTL == nil && snap.MaxTTL != nil {
		d := *snap.MaxTTL
		leaseObj.Spec.MaxTTL = &d
	}
	if live.Renewable == nil && snap.Renewable != nil {
		v := *snap.Renewable
		leaseObj.Spec.Renewable = &v
	}
	if len(live.Warnings) == 0 && len(snap.Warnings) > 0 {
		leaseObj.Spec.Warnings = append([]metav1.Duration{}, snap.Warnings...)
	}
	leaseObj.Spec.Suspension = mergeSuspension(snap.Suspension, live.Suspension)
}

// SnapshotMatches reports whether an existing snapshot still names the same template UID.
func SnapshotMatches(snap *platformv1alpha1.ResolvedTemplateStatus, tmpl *platformv1alpha1.EnvironmentTemplate) bool {
	if snap == nil || tmpl == nil {
		return false
	}
	return snap.TemplateName == tmpl.Name && snap.TemplateUID == string(tmpl.UID)
}
