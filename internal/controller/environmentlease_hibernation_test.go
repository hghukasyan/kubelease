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
	autoscalingv2 "k8s.io/api/autoscaling/v2"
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
)

var _ = Describe("EnvironmentLease hibernation", func() {
	var (
		ctx        context.Context
		reconciler *EnvironmentLeaseReconciler
		clockTime  time.Time
	)

	BeforeEach(func() {
		ctx = context.Background()
		clockTime = time.Now().UTC()
		reconciler = &EnvironmentLeaseReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: record.NewFakeRecorder(1024),
			Clock:    lease.FixedClock{T: clockTime},
		}
	})

	setClock := func(t time.Time) {
		clockTime = t
		reconciler.Clock = lease.FixedClock{T: clockTime}
	}

	newHibernateLease := func(name string) *platformv1alpha1.EnvironmentLease {
		return &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TTL:       &metav1.Duration{Duration: 8 * time.Hour},
				MaxTTL:    &metav1.Duration{Duration: 72 * time.Hour},
				Renewable: ptr.To(true),
				Namespace: platformv1alpha1.NamespaceSpec{Name: "preview-" + name},
				Suspension: &platformv1alpha1.SuspensionPolicy{
					ResumeStrategy: platformv1alpha1.ResumeStrategyManual,
					DesiredState:   platformv1alpha1.SuspensionDesiredActive,
				},
			},
		}
	}

	reconcileUntilPhase := func(name string, phase platformv1alpha1.LeasePhase) *platformv1alpha1.EnvironmentLease {
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
		Eventually(func(g Gomega) {
			_, err := reconciler.Reconcile(ctx, req)
			g.Expect(err).NotTo(HaveOccurred())
			got := &platformv1alpha1.EnvironmentLease{}
			g.Expect(k8sClient.Get(ctx, req.NamespacedName, got)).To(Succeed())
			g.Expect(got.Status.Phase).To(Equal(phase))
		}, "20s", "200ms").Should(Succeed())
		got := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, got)).To(Succeed())
		return got
	}

	createOptedDeployment := func(ns, name string, replicas int32) *appsv1.Deployment {
		d := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Annotations: map[string]string{
					platformv1alpha1.AnnotationSuspendOptIn: platformv1alpha1.AnnotationSuspendOptInValue,
				},
				Labels: map[string]string{"app": name},
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: ptr.To(replicas),
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{
							Name:  "app",
							Image: "nginx:1.27",
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("100m"),
									corev1.ResourceMemory: resource.MustParse("64Mi"),
								},
							},
						}},
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, d)).To(Succeed())
		live := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, live)).To(Succeed())
		return live
	}

	It("suspends opted-in Deployments, preserves PVC/Secret, and resumes by UID", func() {
		name := "lease-hibernate"
		Expect(k8sClient.Create(ctx, newHibernateLease(name))).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &platformv1alpha1.EnvironmentLease{ObjectMeta: metav1.ObjectMeta{Name: name}})
		})
		got := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		ns := got.Status.Namespace

		createOptedDeployment(ns, "web", 2)
		plain := createOptedDeployment(ns, "sidecar", 1)
		plainPatch := plain.DeepCopy()
		plainPatch.Annotations = nil
		Expect(k8sClient.Update(ctx, plainPatch)).To(Succeed())

		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "app-secret", Namespace: ns},
			StringData: map[string]string{"token": "keep-me"},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "app-data", Namespace: ns},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
		})).To(Succeed())

		patched := got.DeepCopy()
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		Expect(k8sClient.Patch(ctx, patched, client.MergeFrom(got))).To(Succeed())

		suspended := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseSuspended)
		Expect(suspended.Status.Suspension).NotTo(BeNil())
		Expect(suspended.Status.Suspension.Workloads).To(HaveLen(1))
		Expect(suspended.Status.Suspension.Workloads[0].Replicas).To(Equal(int32(2)))
		Expect(suspended.Status.EffectiveExpiresAt).NotTo(BeNil())

		web := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, web)).To(Succeed())
		Expect(*web.Spec.Replicas).To(Equal(int32(0)))
		side := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "sidecar"}, side)).To(Succeed())
		Expect(*side.Spec.Replicas).To(Equal(int32(1)))
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "app-secret"}, &corev1.Secret{})).To(Succeed())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "app-data"}, &corev1.PersistentVolumeClaim{})).To(Succeed())

		resume := suspended.DeepCopy()
		now := metav1.NewTime(clockTime)
		resume.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredActive
		resume.Spec.Suspension.ResumeAt = &now
		Expect(k8sClient.Patch(ctx, resume, client.MergeFrom(suspended))).To(Succeed())

		reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, web)).To(Succeed())
		Expect(*web.Spec.Replicas).To(Equal(int32(2)))
	})

	It("blocks suspension when an HPA targets an opted-in Deployment", func() {
		name := "lease-hibernate-hpa"
		Expect(k8sClient.Create(ctx, newHibernateLease(name))).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &platformv1alpha1.EnvironmentLease{ObjectMeta: metav1.ObjectMeta{Name: name}})
		})
		got := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		ns := got.Status.Namespace
		createOptedDeployment(ns, "web", 2)
		Expect(k8sClient.Create(ctx, &autoscalingv2.HorizontalPodAutoscaler{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
			Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
				ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
					APIVersion: "apps/v1", Kind: "Deployment", Name: "web",
				},
				MaxReplicas: 5,
			},
		})).To(Succeed())

		patched := got.DeepCopy()
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		Expect(k8sClient.Patch(ctx, patched, client.MergeFrom(got))).To(Succeed())

		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
		Eventually(func(g Gomega) {
			_, err := reconciler.Reconcile(ctx, req)
			g.Expect(err).NotTo(HaveOccurred())
			current := &platformv1alpha1.EnvironmentLease{}
			g.Expect(k8sClient.Get(ctx, req.NamespacedName, current)).To(Succeed())
			g.Expect(current.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseActive))
			g.Expect(current.Status.Conditions).To(ContainElement(SatisfyAll(
				HaveField("Type", platformv1alpha1.ConditionSuspended),
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", platformv1alpha1.ReasonSuspensionBlocked),
			)))
		}, "15s", "200ms").Should(Succeed())

		web := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, web)).To(Succeed())
		Expect(*web.Spec.Replicas).To(Equal(int32(2)))
	})

	It("recovers a Suspending lease after controller restart without losing replica snapshot", func() {
		name := "lease-hibernate-crash"
		Expect(k8sClient.Create(ctx, newHibernateLease(name))).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &platformv1alpha1.EnvironmentLease{ObjectMeta: metav1.ObjectMeta{Name: name}})
		})
		got := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		ns := got.Status.Namespace
		d := createOptedDeployment(ns, "web", 3)

		patched := got.DeepCopy()
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		Expect(k8sClient.Patch(ctx, patched, client.MergeFrom(got))).To(Succeed())

		current := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, current)).To(Succeed())
		status := current.DeepCopy()
		now := metav1.NewTime(clockTime)
		status.Status.Phase = platformv1alpha1.LeasePhaseSuspending
		status.Status.Suspension = &platformv1alpha1.SuspensionStatus{
			StartedAt: &now,
			Trigger:   platformv1alpha1.SuspensionTriggerDesiredState,
			Workloads: []platformv1alpha1.SuspendedWorkload{{
				Name: "web", UID: string(d.UID), Replicas: 3, CPURequest: "300m", MemoryRequest: "192Mi",
			}},
		}
		Expect(k8sClient.Status().Update(ctx, status)).To(Succeed())

		live := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, live)).To(Succeed())
		livePatch := live.DeepCopy()
		livePatch.Spec.Replicas = ptr.To(int32(0))
		Expect(k8sClient.Patch(ctx, livePatch, client.MergeFrom(live))).To(Succeed())

		suspended := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseSuspended)
		Expect(suspended.Status.Suspension.Workloads[0].Replicas).To(Equal(int32(3)))
	})

	It("does not restore replicas onto a recreated Deployment with a new UID", func() {
		name := "lease-hibernate-uid"
		Expect(k8sClient.Create(ctx, newHibernateLease(name))).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &platformv1alpha1.EnvironmentLease{ObjectMeta: metav1.ObjectMeta{Name: name}})
		})
		got := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		ns := got.Status.Namespace
		createOptedDeployment(ns, "web", 2)

		patched := got.DeepCopy()
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		Expect(k8sClient.Patch(ctx, patched, client.MergeFrom(got))).To(Succeed())
		suspended := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseSuspended)
		oldUID := suspended.Status.Suspension.Workloads[0].UID

		web := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, web)).To(Succeed())
		Expect(k8sClient.Delete(ctx, web)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(apierrors.IsNotFound(
				k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, &appsv1.Deployment{}),
			)).To(BeTrue())
		}, "10s", "200ms").Should(Succeed())

		replacement := createOptedDeployment(ns, "web", 4)
		Expect(string(replacement.UID)).NotTo(Equal(oldUID))

		resume := suspended.DeepCopy()
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, resume)).To(Succeed())
		next := resume.DeepCopy()
		now := metav1.NewTime(clockTime)
		next.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredActive
		next.Spec.Suspension.ResumeAt = &now
		Expect(k8sClient.Patch(ctx, next, client.MergeFrom(resume))).To(Succeed())

		reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		live := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "web"}, live)).To(Succeed())
		Expect(*live.Spec.Replicas).To(Equal(int32(4)))
	})

	It("expires a Suspended environment when maxTTL elapses", func() {
		name := "lease-hibernate-ttl"
		leaseObj := newHibernateLease(name)
		leaseObj.Spec.TTL = &metav1.Duration{Duration: time.Hour}
		leaseObj.Spec.MaxTTL = &metav1.Duration{Duration: time.Hour}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileUntilPhase(name, platformv1alpha1.LeasePhaseActive)
		ns := got.Status.Namespace
		createOptedDeployment(ns, "web", 1)

		patched := got.DeepCopy()
		patched.Spec.Suspension.DesiredState = platformv1alpha1.SuspensionDesiredSuspended
		Expect(k8sClient.Patch(ctx, patched, client.MergeFrom(got))).To(Succeed())
		reconcileUntilPhase(name, platformv1alpha1.LeasePhaseSuspended)

		setClock(got.Status.MaximumExpiresAt.Add(time.Minute))
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
		Eventually(func(g Gomega) {
			_, err := reconciler.Reconcile(ctx, req)
			g.Expect(err).NotTo(HaveOccurred())
			finalizeNamespace(g, ns)
			if apierrors.IsNotFound(k8sClient.Get(ctx, req.NamespacedName, &platformv1alpha1.EnvironmentLease{})) {
				return
			}
			current := &platformv1alpha1.EnvironmentLease{}
			err = k8sClient.Get(ctx, req.NamespacedName, current)
			if apierrors.IsNotFound(err) {
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(current.Status.Phase).To(BeElementOf(
				platformv1alpha1.LeasePhaseExpiring,
				platformv1alpha1.LeasePhaseCleaning,
				platformv1alpha1.LeasePhaseExpired,
			))
		}, "30s", "200ms").Should(Succeed())
	})
})
