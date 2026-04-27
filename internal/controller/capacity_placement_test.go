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
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
	"github.com/hghukasyan/kubelease/internal/lease"
	"github.com/hghukasyan/kubelease/internal/remote"
)

var _ = Describe("Capacity-aware placement", func() {
	var (
		ctx        context.Context
		reconciler *EnvironmentLeaseReconciler
		provider   remote.Provider
		clockTime  time.Time
	)

	BeforeEach(func() {
		ctx = context.Background()
		clockTime = time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		provider = remote.NewProvider(remote.Options{Hub: k8sClient, Scheme: k8sClient.Scheme()})
		reconciler = &EnvironmentLeaseReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: record.NewFakeRecorder(128),
			Clock:    lease.FixedClock{T: clockTime},
			Provider: provider,
		}
	})

	ensureCreds := func(targetName string) {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kubelease-creds"}}
		_ = k8sClient.Create(ctx, ns)
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: targetName + "-kubeconfig", Namespace: "kubelease-creds"},
			Data:       map[string][]byte{"kubeconfig": kubeconfigBytesForEnvtest()},
		}
		_ = k8sClient.Create(ctx, secret)
	}

	readyTarget := func(name string, max *int32, labels map[string]string) *platformv1alpha1.ClusterTarget {
		ensureCreds(name)
		t := &platformv1alpha1.ClusterTarget{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			Spec: platformv1alpha1.ClusterTargetSpec{
				Credentials: platformv1alpha1.ClusterCredentials{
					SecretRef: platformv1alpha1.SecretKeySelector{
						Name: name + "-kubeconfig", Namespace: "kubelease-creds", Key: "kubeconfig",
					},
				},
				MaxActiveLeases: max,
			},
		}
		Expect(k8sClient.Create(ctx, t)).To(Succeed())
		now := metav1.NewTime(clockTime)
		t.Status.Conditions = []metav1.Condition{{
			Type: platformv1alpha1.ClusterTargetConditionReady, Status: metav1.ConditionTrue,
			Reason: platformv1alpha1.ReasonClusterReachable, LastTransitionTime: now,
		}}
		t.Status.Capacity = &platformv1alpha1.ClusterCapacityStatus{ObservedAt: &now}
		Expect(k8sClient.Status().Update(ctx, t)).To(Succeed())
		return t
	}

	newLease := func(name string, cluster string) *platformv1alpha1.EnvironmentLease {
		return &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				ClusterRef: &platformv1alpha1.LocalObjectReference{Name: cluster},
				TTL:        &metav1.Duration{Duration: time.Hour},
				Renewable:  ptr.To(true),
				Namespace:  platformv1alpha1.NamespaceSpec{Name: name + "-ns"},
			},
		}
	}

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

	It("prevents concurrent reservations from exceeding the environment budget", func() {
		max := int32(1)
		readyTarget("budget-east", &max, map[string]string{"kubelease.io/tier": "dev"})
		Expect(k8sClient.Create(ctx, newLease("cap-a", "budget-east"))).To(Succeed())
		Expect(k8sClient.Create(ctx, newLease("cap-b", "budget-east"))).To(Succeed())

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "cap-a"}})
			_, _ = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "cap-a"}})
		}()
		go func() {
			defer wg.Done()
			_, _ = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "cap-b"}})
			_, _ = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "cap-b"}})
		}()
		wg.Wait()
		_ = reconcileN("cap-a", 3)
		_ = reconcileN("cap-b", 3)

		a := &platformv1alpha1.EnvironmentLease{}
		b := &platformv1alpha1.EnvironmentLease{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "cap-a"}, a)).To(Succeed())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "cap-b"}, b)).To(Succeed())
		active := 0
		pending := 0
		for _, l := range []*platformv1alpha1.EnvironmentLease{a, b} {
			if l.Status.Namespace != "" {
				active++
			}
			if l.Status.Phase == platformv1alpha1.LeasePhasePending {
				pending++
			}
		}
		Expect(active).To(Equal(1))
		Expect(pending).To(Equal(1))
	})

	It("recovers reservations after controller restart", func() {
		max := int32(2)
		readyTarget("recover-east", &max, nil)
		Expect(k8sClient.Create(ctx, newLease("recover-lease", "recover-east"))).To(Succeed())
		got := reconcileN("recover-lease", 3)
		Expect(got.Status.Namespace).NotTo(BeEmpty())

		restarted := &EnvironmentLeaseReconciler{
			Client: k8sClient, Scheme: k8sClient.Scheme(),
			Recorder: record.NewFakeRecorder(32),
			Clock:    lease.FixedClock{T: clockTime},
			Provider: provider,
		}
		_, err := restarted.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "recover-lease"}})
		Expect(err).NotTo(HaveOccurred())
		totals, err := capacity.LoadTotals(ctx, k8sClient, "recover-east")
		Expect(err).NotTo(HaveOccurred())
		Expect(totals.Leases).To(Equal(int32(1)))
	})

	It("garbage-collects orphaned reservations", func() {
		ledger := &platformv1alpha1.ClusterCapacityLedger{
			ObjectMeta: metav1.ObjectMeta{Name: "orphan-east"},
			Spec: platformv1alpha1.ClusterCapacityLedgerSpec{
				ClusterName: "orphan-east",
				Reservations: []platformv1alpha1.CapacityReservation{{
					LeaseName: "missing-lease", LeaseUID: "uid-missing",
					Phase: platformv1alpha1.ReservationPhaseReserved, Slots: 1,
				}},
			},
		}
		Expect(k8sClient.Create(ctx, ledger)).To(Succeed())
		r := &ClusterCapacityReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "orphan-east"}})
		Expect(err).NotTo(HaveOccurred())
		got := &platformv1alpha1.ClusterCapacityLedger{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "orphan-east"}, got)).To(Succeed())
		Expect(got.Spec.Reservations).To(BeEmpty())
	})

	It("rejects stale telemetry for capacity-aware strategies", func() {
		t := readyTarget("stale-east", nil, map[string]string{"kubelease.io/tier": "dev"})
		old := metav1.NewTime(clockTime.Add(-10 * time.Minute))
		t.Status.Capacity = &platformv1alpha1.ClusterCapacityStatus{ObservedAt: &old, Stale: true}
		Expect(k8sClient.Status().Update(ctx, t)).To(Succeed())

		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "stale-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				TTL:       &metav1.Duration{Duration: time.Hour},
				Namespace: platformv1alpha1.NamespaceSpec{Name: "stale-ns"},
				Placement: &platformv1alpha1.PlacementSpec{
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
					Strategy: platformv1alpha1.PlacementStrategyBalanced,
				},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("stale-lease", 2)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhasePending))
	})

	It("enforces policy placement selectors", func() {
		readyTarget("prod-east", nil, map[string]string{"kubelease.io/tier": "prod"})
		pol := &platformv1alpha1.EnvironmentLeasePolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "dev-only-place"},
			Spec: platformv1alpha1.EnvironmentLeasePolicySpec{
				TTL: &platformv1alpha1.DurationPolicy{Default: &metav1.Duration{Duration: time.Hour}},
				Placement: &platformv1alpha1.PlacementSpec{
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, pol)).To(Succeed())
		leaseObj := &platformv1alpha1.EnvironmentLease{
			ObjectMeta: metav1.ObjectMeta{Name: "policy-lease"},
			Spec: platformv1alpha1.EnvironmentLeaseSpec{
				PolicyRef:  &platformv1alpha1.LocalObjectReference{Name: "dev-only-place"},
				ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "prod-east"},
				Namespace:  platformv1alpha1.NamespaceSpec{Name: "policy-ns"},
			},
		}
		Expect(k8sClient.Create(ctx, leaseObj)).To(Succeed())
		got := reconcileN("policy-lease", 2)
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.LeasePhaseFailed))
	})

	It("marks telemetry stale when the remote API is unreachable", func() {
		ensureCreds("down-east")
		t := &platformv1alpha1.ClusterTarget{
			ObjectMeta: metav1.ObjectMeta{Name: "down-east"},
			Spec: platformv1alpha1.ClusterTargetSpec{
				Credentials: platformv1alpha1.ClusterCredentials{
					SecretRef: platformv1alpha1.SecretKeySelector{
						Name: "down-east-kubeconfig", Namespace: "kubelease-creds", Key: "kubeconfig",
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, t)).To(Succeed())
		tr := &ClusterTargetReconciler{
			Client: k8sClient, Scheme: k8sClient.Scheme(), Provider: provider,
			ProbeVersion: func(context.Context, *rest.Config) (string, error) {
				return "", fmt.Errorf("dial tcp: connection refused")
			},
		}
		req := reconcile.Request{NamespacedName: types.NamespacedName{Name: "down-east"}}
		_, err := tr.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		_, err = tr.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		got := &platformv1alpha1.ClusterTarget{}
		Expect(k8sClient.Get(ctx, req.NamespacedName, got)).To(Succeed())
		Expect(got.Status.Capacity).NotTo(BeNil())
		Expect(got.Status.Capacity.Stale).To(BeTrue())
		Expect(got.Status.Capacity.TelemetryError).To(ContainSubstring("connection refused"))
	})
})
