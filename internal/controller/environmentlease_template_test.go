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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/remote"
)

var _ = Describe("EnvironmentTemplate resolution", func() {
	var (
		ctx        context.Context
		reconciler *EnvironmentLeaseReconciler
		clockTime  time.Time
	)

	BeforeEach(func() {
		ctx = context.Background()
		clockTime = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
		reconciler = &EnvironmentLeaseReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: record.NewFakeRecorder(128),
			Clock:    lease.FixedClock{T: clockTime},
		}
	})

	reconcileN := func(name string, n int) *platformv1alpha1.EnvironmentLease {
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
		for i := 0; i < n; i++ {
			_, err := reconciler.Reconcile(ctx, req)
			Expect(err).NotTo(HaveOccurred())
		}
		got := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, req.NamespacedName, got)).To(Succeed())
		return got
	}

	reconcileCleanup := func(name, ns string, n int) {
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
		for i := 0; i < n; i++ {
			_, err := reconciler.Reconcile(ctx, req)
			Expect(err).NotTo(HaveOccurred())
			if ns != "" {
				finalizeNamespace(Default, ns)
			}
		}
	}

	It("provisions from template defaults and snapshots configuration", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "backend-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:    &metav1.Duration{Duration: 8 * time.Hour},
				MaxTTL: &metav1.Duration{Duration: 72 * time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{
					Name:   "preview-from-template",
					Labels: map[string]string{"environment": "preview"},
				},
				Quota: &platformv1alpha1.QuotaSpec{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
				},
				NetworkPolicy: &platformv1alpha1.TemplateNetworkPolicySpec{DefaultDeny: ptr.To(true)},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())

		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "tmpl-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "backend-preview"},
				TTL:         &metav1.Duration{Duration: 4 * time.Hour},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())

		got := reconcileN("tmpl-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))
		Expect(got.Status.Namespace).To(Equal("preview-from-template"))
		Expect(got.Status.ResolvedTemplate).NotTo(BeNil())
		Expect(got.Status.ResolvedTemplate.TemplateName).To(Equal("backend-preview"))
		Expect(got.Status.ResolvedTemplate.ConfigHash).NotTo(BeEmpty())
		Expect(got.Status.Effective).NotTo(BeNil())
		Expect(got.Status.Effective.TTL.Duration).To(Equal(4 * time.Hour))
		Expect(lease.ConditionTrue(got, platformv1alpha1.ConditionTemplateResolved)).To(BeTrue())

		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "preview-from-template"}, ns)).To(Succeed())
		Expect(ns.Labels["environment"]).To(Equal("preview"))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("tmpl-lease", "preview-from-template", 4)
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})

	It("keeps snapshot stable across template updates and controller restart", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "stable-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL: &metav1.Duration{Duration: 6 * time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{
					Name:   "preview-stable",
					Labels: map[string]string{"tier": "a"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "stable-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "stable-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("stable-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))
		hash := got.Status.ResolvedTemplate.ConfigHash
		uid := got.Status.ResolvedTemplate.TemplateUID

		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "stable-preview"}, tmpl)).To(Succeed())
		tmpl.Spec.Namespace.Labels = map[string]string{"tier": "b"}
		tmpl.Spec.TTL = &metav1.Duration{Duration: 1 * time.Hour}
		Expect(k8sClient.Update(ctx, tmpl)).To(Succeed())

		restarted := &EnvironmentLeaseReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: record.NewFakeRecorder(32),
			Clock:    lease.FixedClock{T: clockTime},
		}
		_, err := restarted.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "stable-lease"}})
		Expect(err).NotTo(HaveOccurred())

		after := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "stable-lease"}, after)).To(Succeed())
		Expect(after.Status.ResolvedTemplate.ConfigHash).To(Equal(hash))
		Expect(after.Status.ResolvedTemplate.TemplateUID).To(Equal(uid))
		Expect(after.Status.Effective.TTL.Duration).To(Equal(6 * time.Hour))

		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "preview-stable"}, ns)).To(Succeed())
		Expect(ns.Labels["tier"]).To(Equal("a"))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("stable-lease", "preview-stable", 4)
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})

	It("rejects template UID mismatch before provisioning", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "uid-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:       &metav1.Duration{Duration: 2 * time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-uid"},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "uid-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "uid-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		_ = reconcileN("uid-lease", 2)
		got := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "uid-lease"}, got)).To(Succeed())
		Expect(got.Status.ResolvedTemplate).NotTo(BeNil())

		Expect(k8sClient.Delete(ctx, tmpl)).To(Succeed())
		recreated := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "uid-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:       &metav1.Duration{Duration: 2 * time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-uid"},
			},
		}
		Expect(k8sClient.Create(ctx, recreated)).To(Succeed())

		// Force the lease back to unprovisioned to simulate crash before namespace persist.
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "uid-lease"}, got)).To(Succeed())
		got.Status.Namespace = ""
		got.Status.NamespaceUID = ""
		Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "uid-lease"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "uid-lease"}, got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseFailed))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("uid-lease", "preview-uid", 4)
			_ = k8sClient.Delete(ctx, recreated)
		})
	})

	It("rejects disallowed overrides and restricted access", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "locked-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:              &metav1.Duration{Duration: 2 * time.Hour},
				Namespace:        platformv1alpha1.NamespaceSpec{Name: "preview-locked"},
				AllowedOverrides: []string{"ttl"},
				Access: &platformv1alpha1.TemplateAccess{
					Mode: platformv1alpha1.TemplateAccessRestricted,
					Selector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"team": "payments"},
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())

		denied := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "denied-lease", Labels: map[string]string{"team": "other"}},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "locked-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, denied)).To(Succeed())
		got := reconcileN("denied-lease", 2)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseFailed))

		override := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "override-lease", Labels: map[string]string{"team": "payments"}},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "locked-preview"},
				Quota: &platformv1alpha1.QuotaSpec{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8")},
				},
			},
		}
		Expect(k8sClient.Create(ctx, override)).To(Succeed())
		got = reconcileN("override-lease", 2)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseFailed))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, denied)
			_ = k8sClient.Delete(ctx, override)
			reconcileCleanup("denied-lease", "", 3)
			reconcileCleanup("override-lease", "", 3)
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})

	It("enforces newly restrictive policy against a frozen snapshot", func() {
		pol := &platformv1alpha1.EnvironmentLeasePolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "tmpl-pol"},
			Spec: platformv1alpha1.EnvironmentLeasePolicySpec{
				TTL: &platformv1alpha1.DurationPolicy{
					Maximum: &metav1.Duration{Duration: 24 * time.Hour},
				},
			},
		}
		Expect(k8sClient.Create(ctx, pol)).To(Succeed())
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "policy-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:       &metav1.Duration{Duration: 8 * time.Hour},
				PolicyRef: &platformv1alpha1.LocalObjectReference{Name: "tmpl-pol"},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-policy-tmpl"},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "policy-tmpl-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "policy-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("policy-tmpl-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))

		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "tmpl-pol"}, pol)).To(Succeed())
		pol.Spec.TTL.Maximum = &metav1.Duration{Duration: 1 * time.Hour}
		Expect(k8sClient.Update(ctx, pol)).To(Succeed())
		got = reconcileN("policy-tmpl-lease", 1)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseFailed))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("policy-tmpl-lease", "preview-policy-tmpl", 5)
			_ = k8sClient.Delete(ctx, tmpl)
			_ = k8sClient.Delete(ctx, pol)
		})
	})

	It("hibernates using template suspension defaults", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "hibernate-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:       &metav1.Duration{Duration: 8 * time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-hibernate-tmpl"},
				Suspension: &platformv1alpha1.SuspensionPolicy{
					ResumeStrategy: platformv1alpha1.ResumeStrategyManual,
				},
				AllowedOverrides: []string{"ttl", "suspension"},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "hibernate-tmpl-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "hibernate-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("hibernate-tmpl-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))

		replicas := int32(1)
		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "web",
				Namespace: "preview-hibernate-tmpl",
				Annotations: map[string]string{
					platformv1alpha1.AnnotationSuspendOptIn: platformv1alpha1.AnnotationSuspendOptInValue,
				},
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "web"}},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "pause"}}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, dep)).To(Succeed())

		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "hibernate-tmpl-lease"}, got)).To(Succeed())
		got.Spec.Suspension = &platformv1alpha1.SuspensionPolicy{
			DesiredState: platformv1alpha1.SuspensionDesiredSuspended,
		}
		Expect(k8sClient.Update(ctx, got)).To(Succeed())
		got = reconcileN("hibernate-tmpl-lease", 4)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseSuspended))

		got.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredActive
		now := metav1.NewTime(clockTime)
		got.Spec.Suspension.ResumeAt = &now
		Expect(k8sClient.Update(ctx, got)).To(Succeed())
		got = reconcileN("hibernate-tmpl-lease", 4)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("hibernate-tmpl-lease", "preview-hibernate-tmpl", 5)
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})

	It("provisions a templated lease onto a ClusterTarget", func() {
		provider := remote.NewProvider(remote.Options{Hub: k8sClient, Scheme: k8sClient.Scheme()})
		reconciler.Provider = provider

		secretNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kubelease-tmpl-creds"}}
		_ = k8sClient.Create(ctx, secretNS)
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "tmpl-east-kubeconfig", Namespace: "kubelease-tmpl-creds"},
			Data:       map[string][]byte{"kubeconfig": kubeconfigBytesForEnvtest()},
		}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, secret))).To(Succeed())
		target := &platformv1alpha1.ClusterTarget{
			ObjectMeta: metav1.ObjectMeta{Name: "tmpl-east"},
			Spec: platformv1alpha1.ClusterTargetSpec{
				Credentials: platformv1alpha1.ClusterCredentials{
					SecretRef: platformv1alpha1.SecretKeySelector{
						Name: "tmpl-east-kubeconfig", Namespace: "kubelease-tmpl-creds", Key: "kubeconfig",
					},
				},
			},
		}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, target))).To(Succeed())

		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "remote-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:        &metav1.Duration{Duration: 2 * time.Hour},
				ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "tmpl-east"},
				Namespace:  platformv1alpha1.NamespaceSpec{Name: "preview-remote-tmpl"},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "remote-tmpl-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "remote-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("remote-tmpl-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))
		Expect(got.Status.Cluster).NotTo(BeNil())
		Expect(got.Status.Cluster.Name).To(Equal("tmpl-east"))

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, leaseObj)
			reconcileCleanup("remote-tmpl-lease", "preview-remote-tmpl", 5)
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})

	It("expires and cleans up a templated lease with ownership checks", func() {
		tmpl := &platformv1alpha1.EnvironmentTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "ttl-preview"},
			Spec: platformv1alpha1.EnvironmentTemplateSpec{
				TTL:       &metav1.Duration{Duration: 30 * time.Minute},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-ttl-tmpl"},
			},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "ttl-tmpl-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TemplateRef: &platformv1alpha1.LocalObjectReference{Name: "ttl-preview"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("ttl-tmpl-lease", 3)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))
		Expect(got.Status.ExpiresAt).NotTo(BeNil())

		reconciler.Clock = lease.FixedClock{T: got.Status.ExpiresAt.Add(time.Minute)}
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: "ttl-tmpl-lease"}}
		Eventually(func(g Gomega) {
			_, err := reconciler.Reconcile(ctx, req)
			g.Expect(err).NotTo(HaveOccurred())
			finalizeNamespace(g, "preview-ttl-tmpl")
			nsErr := k8sClient.Get(ctx, types.NamespacedName{Name: "preview-ttl-tmpl"}, &corev1.Namespace{})
			if apierrors.IsNotFound(nsErr) {
				_, err = reconciler.Reconcile(ctx, req)
				g.Expect(err).NotTo(HaveOccurred())
			}
			g.Expect(apierrors.IsNotFound(
				k8sClient.Get(ctx, types.NamespacedName{Name: "preview-ttl-tmpl"}, &corev1.Namespace{}),
			)).To(BeTrue())
			g.Expect(apierrors.IsNotFound(
				k8sClient.Get(ctx, req.NamespacedName, &platformv1alpha1.EnvironmentLease{}),
			)).To(BeTrue())
		}, "30s", "200ms").Should(Succeed())

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, tmpl)
		})
	})
})
