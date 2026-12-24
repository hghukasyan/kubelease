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
	"fmt"
	"regexp"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/resources"
)

var secretKeyPattern = regexp.MustCompile(`(?i)(password|passwd|secret|token|credential|api[_-]?key|private[_-]?key)`)

var reservedLabelKeys = map[string]struct{}{
	platformv1alpha1.LabelManagedBy: {},
	platformv1alpha1.LabelLease:     {},
}

var reservedAnnotationKeys = map[string]struct{}{
	platformv1alpha1.AnnotationLeaseUID:                 {},
	platformv1alpha1.AnnotationControlClusterID:         {},
	platformv1alpha1.AnnotationTargetIdentity:           {},
	platformv1alpha1.AnnotationForceCleanupAcknowledged: {},
}

// DefaultAllowedOverrides is used when a template omits spec.allowedOverrides.
var DefaultAllowedOverrides = []string{
	"ttl",
	"maxTTL",
	"idleTTL",
	"owner",
	"namespace.name",
	"namespace.generateName",
}

// AllowedOverrideSet is the complete set of lease fields a template may permit.
var AllowedOverrideSet = map[string]struct{}{
	"ttl":                    {},
	"maxTTL":                 {},
	"idleTTL":                {},
	"renewable":              {},
	"warnings":               {},
	"owner":                  {},
	"namespace.name":         {},
	"namespace.generateName": {},
	"namespace.labels":       {},
	"namespace.annotations":  {},
	"quota":                  {},
	"limits":                 {},
	"networkPolicy":          {},
	"suspension":             {},
	"clusterRef":             {},
	"placement":              {},
	"policyRef":              {},
	"cleanupPolicy":          {},
}

// ValidateTemplate performs schema-adjacent checks that do not contact the API.
func ValidateTemplate(tmpl *platformv1alpha1.EnvironmentTemplate) error {
	if tmpl == nil {
		return Errors{fieldErrorf("metadata", "template is nil")}
	}
	var errs Errors
	if tmpl.Name == "" {
		errs = appendErr(errs, "metadata.name", "template name is required")
	}
	spec := tmpl.Spec
	if spec.TTL != nil && spec.TTL.Duration <= 0 {
		errs = appendErr(errs, "spec.ttl", "must be greater than zero")
	}
	if spec.MaxTTL != nil && spec.MaxTTL.Duration <= 0 {
		errs = appendErr(errs, "spec.maxTTL", "must be greater than zero")
	}
	if spec.TTL != nil && spec.MaxTTL != nil && spec.MaxTTL.Duration < spec.TTL.Duration {
		errs = appendErr(errs, "spec.maxTTL", "must be >= spec.ttl")
	}
	if spec.IdleTTL != nil && spec.IdleTTL.Duration <= 0 {
		errs = appendErr(errs, "spec.idleTTL", "must be greater than zero")
	}
	if err := lease.ValidateWarnings(spec.Warnings); err != nil {
		errs = appendErr(errs, "spec.warnings", err.Error())
	}
	if err := lease.ValidateSuspension(spec.Suspension); err != nil {
		errs = appendErr(errs, "spec.suspension", err.Error())
	}
	if spec.ClusterRef != nil && spec.ClusterRef.Name != "" && spec.Placement != nil {
		errs = appendErr(errs, "spec", "clusterRef and placement are mutually exclusive")
	}
	if spec.Namespace.Name != "" && resources.IsProtectedNamespace(spec.Namespace.Name) {
		errs = appendErr(errs, "spec.namespace.name", "cannot manage protected namespace "+spec.Namespace.Name)
	}
	errs = append(errs, validateMap("spec.namespace.labels", spec.Namespace.Labels, reservedLabelKeys, true)...)
	errs = append(errs, validateMap("spec.namespace.annotations", spec.Namespace.Annotations, reservedAnnotationKeys, false)...)
	for _, o := range spec.AllowedOverrides {
		if _, ok := AllowedOverrideSet[o]; !ok {
			errs = appendErr(errs, "spec.allowedOverrides", "unknown override field "+o)
		}
	}
	if spec.Access != nil {
		mode := spec.Access.Mode
		if mode == "" {
			mode = platformv1alpha1.TemplateAccessPublic
		}
		switch mode {
		case platformv1alpha1.TemplateAccessPublic, platformv1alpha1.TemplateAccessRestricted:
		default:
			errs = appendErr(errs, "spec.access.mode", "must be Public or Restricted")
		}
		if mode == platformv1alpha1.TemplateAccessRestricted {
			if spec.Access.Selector == nil {
				errs = appendErr(errs, "spec.access.selector", "required when mode is Restricted")
			} else if _, err := metav1.LabelSelectorAsSelector(spec.Access.Selector); err != nil {
				errs = appendErr(errs, "spec.access.selector", err.Error())
			}
		}
	}
	if errs.Empty() {
		return nil
	}
	return errs
}

func validateMap(path string, m map[string]string, reserved map[string]struct{}, labelsMap bool) Errors {
	var errs Errors
	if len(m) > platformv1alpha1.MaxTemplateMapEntries {
		errs = appendErr(errs, path, fmt.Sprintf("exceeds maximum of %d entries", platformv1alpha1.MaxTemplateMapEntries))
	}
	for k, v := range m {
		if k == "" {
			errs = appendErr(errs, path, "empty key is not allowed")
			continue
		}
		if _, ok := reserved[k]; ok {
			errs = appendErr(errs, path+"."+k, "reserved KubeLease ownership key cannot be set")
		}
		if labelsMap && (k == platformv1alpha1.LabelManagedBy || k == platformv1alpha1.LabelLease) {
			errs = appendErr(errs, path+"."+k, "reserved KubeLease ownership key cannot be set")
		}
		if strings.HasPrefix(k, "kubelease.io/") {
			errs = appendErr(errs, path+"."+k, "kubelease.io/* keys are reserved")
		}
		if secretKeyPattern.MatchString(k) || secretKeyPattern.MatchString(v) || strings.Contains(v, "-----BEGIN") {
			errs = appendErr(errs, path+"."+k, "secret values must not be embedded in templates")
		}
	}
	return errs
}

// Authorize checks template access. It fails closed when Restricted access
// cannot be evaluated. Lease labels are an additional gate, not identity.
func Authorize(leaseObj *platformv1alpha1.EnvironmentLease, tmpl *platformv1alpha1.EnvironmentTemplate) error {
	if tmpl == nil {
		return FieldError{Field: "spec.templateRef", Message: "template is missing; authorization cannot be established"}
	}
	access := tmpl.Spec.Access
	if access == nil {
		return nil
	}
	mode := access.Mode
	if mode == "" {
		mode = platformv1alpha1.TemplateAccessPublic
	}
	if mode == platformv1alpha1.TemplateAccessPublic {
		return nil
	}
	if mode != platformv1alpha1.TemplateAccessRestricted {
		return FieldError{Field: "spec.access.mode", Message: "unknown access mode; failing closed"}
	}
	if access.Selector == nil {
		return FieldError{Field: "spec.access.selector", Message: "Restricted access requires a selector; failing closed"}
	}
	sel, err := metav1.LabelSelectorAsSelector(access.Selector)
	if err != nil {
		return FieldError{Field: "spec.access.selector", Message: "invalid selector; failing closed: " + err.Error()}
	}
	leaseLabels := labels.Set{}
	if leaseObj != nil {
		leaseLabels = labels.Set(leaseObj.Labels)
	}
	if !sel.Matches(leaseLabels) {
		return FieldError{Field: "metadata.labels", Message: "lease labels do not match template access selector"}
	}
	return nil
}
