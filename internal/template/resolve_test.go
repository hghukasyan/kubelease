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
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/policy"
)

func TestResolveTemplateDefaultsAndTTLOverride(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "payment-pr-123"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			TemplateRef: &platformv1alpha1.LocalObjectReference{Name: tmpl.Name},
			TTL:         &metav1.Duration{Duration: 4 * time.Hour},
		},
	}
	got, err := Resolve(Input{Lease: leaseObj, Template: tmpl, Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.TTL == nil || got.Spec.TTL.Duration != 4*time.Hour {
		t.Fatalf("ttl=%v", got.Spec.TTL)
	}
	if got.Spec.MaxTTL == nil || got.Spec.MaxTTL.Duration != 72*time.Hour {
		t.Fatalf("maxTTL=%v", got.Spec.MaxTTL)
	}
	if got.Spec.Quota == nil {
		t.Fatal("expected template quota")
	}
	if got.Spec.NetworkPolicy == nil || !got.Spec.NetworkPolicy.DefaultDeny {
		t.Fatal("expected default deny from template")
	}
	if got.Snapshot == nil || got.Snapshot.TemplateUID != string(tmpl.UID) {
		t.Fatal("expected snapshot uid")
	}
	again, err := Resolve(Input{Lease: leaseObj, Template: tmpl, Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if again.ConfigHash != got.ConfigHash {
		t.Fatalf("hash not deterministic: %s vs %s", got.ConfigHash, again.ConfigHash)
	}
}

func TestResolveRejectsDisallowedOverride(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			TemplateRef: &platformv1alpha1.LocalObjectReference{Name: tmpl.Name},
			Quota: &platformv1alpha1.QuotaSpec{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8")},
			},
		},
	}
	_, err := Resolve(Input{Lease: leaseObj, Template: tmpl})
	if err == nil {
		t.Fatal("expected override rejection")
	}
	if Reason(err) != "OverrideRejected" && Reason(err) != "TemplateInvalid" {
		t.Fatalf("reason=%s err=%v", Reason(err), err)
	}
}

func TestResolveExplicitFalseRenewable(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	tmpl.Spec.AllowedOverrides = append(append([]string{}, DefaultAllowedOverrides...), "renewable")
	tmpl.Spec.Renewable = ptr.To(true)
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			TemplateRef: &platformv1alpha1.LocalObjectReference{Name: tmpl.Name},
			Renewable:   ptr.To(false),
		},
	}
	got, err := Resolve(Input{Lease: leaseObj, Template: tmpl})
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.Renewable == nil || *got.Spec.Renewable {
		t.Fatal("explicit false must win over template true")
	}
}

func TestPolicyRemainsAuthoritative(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			TemplateRef: &platformv1alpha1.LocalObjectReference{Name: tmpl.Name},
			TTL:         &metav1.Duration{Duration: 4 * time.Hour},
		},
	}
	got, err := Resolve(Input{Lease: leaseObj, Template: tmpl})
	if err != nil {
		t.Fatal(err)
	}
	pol := &platformv1alpha1.EnvironmentLeasePolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "preview-default"},
		Spec: platformv1alpha1.EnvironmentLeasePolicySpec{
			TTL: &platformv1alpha1.DurationPolicy{
				Maximum: &metav1.Duration{Duration: 2 * time.Hour},
			},
		},
	}
	if _, err := policy.Resolve(got.Spec, pol); err == nil {
		t.Fatal("policy maximum must reject template/lease ttl")
	}
}

func TestRestrictedAccessFailsClosed(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	tmpl.Spec.Access = &platformv1alpha1.TemplateAccess{
		Mode: platformv1alpha1.TemplateAccessRestricted,
		Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"kubelease.io/team": "payments"},
		},
	}
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"kubelease.io/team": "other"}},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			TemplateRef: &platformv1alpha1.LocalObjectReference{Name: tmpl.Name},
		},
	}
	if _, err := Resolve(Input{Lease: leaseObj, Template: tmpl}); err == nil {
		t.Fatal("expected access denial")
	}
}

func TestReservedOwnershipLabelsRejected(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	tmpl.Spec.Namespace.Labels = map[string]string{platformv1alpha1.LabelManagedBy: "spoof"}
	if err := ValidateTemplate(tmpl); err == nil {
		t.Fatal("expected reserved label rejection")
	}
}

func TestValidateRejectsSecretEmbedding(t *testing.T) {
	t.Parallel()
	tmpl := sampleTemplate()
	tmpl.Spec.Namespace.Annotations = map[string]string{"db-password": "hunter2"}
	if err := ValidateTemplate(tmpl); err == nil {
		t.Fatal("expected secret rejection")
	}
}

func sampleTemplate() *platformv1alpha1.EnvironmentTemplate {
	return &platformv1alpha1.EnvironmentTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: "backend-preview", UID: "tmpl-uid-1", Generation: 3},
		Spec: platformv1alpha1.EnvironmentTemplateSpec{
			TTL:    &metav1.Duration{Duration: 8 * time.Hour},
			MaxTTL: &metav1.Duration{Duration: 72 * time.Hour},
			Namespace: platformv1alpha1.NamespaceSpec{
				GenerateName: "preview-",
				Labels:       map[string]string{"environment": "preview"},
			},
			Quota: &platformv1alpha1.QuotaSpec{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("2"),
					corev1.ResourceMemory: resource.MustParse("4Gi"),
				},
			},
			NetworkPolicy: &platformv1alpha1.TemplateNetworkPolicySpec{DefaultDeny: ptr.To(true)},
			PolicyRef:     &platformv1alpha1.LocalObjectReference{Name: "preview-default"},
		},
	}
}
