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
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func TestSuspendAndResumePatchDesiredState(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "demo"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-demo"},
			Suspension: &platformv1alpha1.SuspensionPolicy{
				DesiredState: platformv1alpha1.SuspensionDesiredActive,
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Phase: platformv1alpha1.LeasePhaseActive,
			ExpiresAt: func() *metav1.Time {
				t := metav1.NewTime(time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
				return &t
			}(),
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(leaseObj).WithStatusSubresource(leaseObj).Build()
	ctx := context.Background()

	if err := runSuspend(ctx, c, "demo"); err != nil {
		t.Fatal(err)
	}
	got := &platformv1alpha1.EnvironmentLease{}
	if err := c.Get(ctx, types.NamespacedName{Name: "demo"}, got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Suspension.DesiredState != platformv1alpha1.SuspensionDesiredSuspended {
		t.Fatalf("desiredState = %s", got.Spec.Suspension.DesiredState)
	}

	got.Status.Phase = platformv1alpha1.LeasePhaseSuspended
	if err := c.Status().Update(ctx, got); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	if err := runResume(ctx, c, "demo", now); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: "demo"}, got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Suspension.DesiredState != platformv1alpha1.SuspensionDesiredActive {
		t.Fatalf("desiredState = %s", got.Spec.Suspension.DesiredState)
	}
	if got.Spec.Suspension.ResumeAt == nil || !got.Spec.Suspension.ResumeAt.Time.Equal(now) {
		t.Fatalf("resumeAt = %v", got.Spec.Suspension.ResumeAt)
	}
	if got.Status.ExpiresAt == nil || got.Status.ExpiresAt.UTC().Format(time.RFC3339) != "2026-12-25T00:00:00Z" {
		t.Fatalf("resume must not change hard expiresAt: %v", got.Status.ExpiresAt)
	}
}
