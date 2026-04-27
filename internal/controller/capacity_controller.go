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
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/capacity"
)

const capacityGCAfter = 30 * time.Second

// ClusterCapacityReconciler recovers reservations after restart and garbage-collects orphans.
type ClusterCapacityReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Clock  func() time.Time
}

func (r *ClusterCapacityReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock()
	}
	return time.Now().UTC()
}

// +kubebuilder:rbac:groups=platform.kubelease.io,resources=clustercapacityledgers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=platform.kubelease.io,resources=clustercapacityledgers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=platform.kubelease.io,resources=environmentleases,verbs=get;list;watch

// Reconcile garbage-collects orphaned reservations and refreshes ledger totals.
func (r *ClusterCapacityReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ledger := &platformv1alpha1.ClusterCapacityLedger{}
	if err := r.Get(ctx, req.NamespacedName, ledger); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if _, err := capacity.CollectOrphans(ctx, r.Client, ledger); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.Get(ctx, req.NamespacedName, ledger); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if ledger.Spec.ClusterName == platformv1alpha1.LocalClusterName || ledger.Name == platformv1alpha1.LocalClusterName {
		r.refreshLocal(ctx, ledger)
	}

	totals := capacity.TotalsFromLedger(ledger)
	cpu := totals.ReservedCPU.DeepCopy()
	mem := totals.ReservedMemory.DeepCopy()
	ledger.Status.ReservedLeases = totals.Leases
	ledger.Status.ReservedCPU = &cpu
	ledger.Status.ReservedMemory = &mem
	ledger.Status.ObservedGeneration = ledger.Generation
	if err := r.Status().Update(ctx, ledger); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: capacityGCAfter}, nil
}

func (r *ClusterCapacityReconciler) refreshLocal(ctx context.Context, ledger *platformv1alpha1.ClusterCapacityLedger) {
	now := r.now()
	st := ledger.Status.Capacity
	if st == nil {
		st = &platformv1alpha1.ClusterCapacityStatus{}
	}
	snap, err := capacity.Discover(ctx, r.Client, now)
	if err != nil {
		st.TelemetryError = err.Error()
		st.Stale = true
		st.SchedulabilityGuaranteed = false
		ledger.Status.Capacity = st
		return
	}
	capacity.ApplyToStatus(st, snap, now, platformv1alpha1.DefaultCapacityStaleAfter)
	ledger.Status.Capacity = st
}

// EnsureLocalLedger creates the local capacity ledger if missing.
func EnsureLocalLedger(ctx context.Context, c client.Client) error {
	ledger := &platformv1alpha1.ClusterCapacityLedger{}
	err := c.Get(ctx, client.ObjectKey{Name: platformv1alpha1.LocalClusterName}, ledger)
	if err == nil {
		return nil
	}
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	ledger = &platformv1alpha1.ClusterCapacityLedger{
		ObjectMeta: metav1.ObjectMeta{Name: platformv1alpha1.LocalClusterName},
		Spec: platformv1alpha1.ClusterCapacityLedgerSpec{
			ClusterName: platformv1alpha1.LocalClusterName,
		},
	}
	if err := c.Create(ctx, ledger); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create local capacity ledger: %w", err)
	}
	return nil
}

// LocalCapacityRunnable periodically refreshes local cluster telemetry.
type LocalCapacityRunnable struct {
	Client   client.Client
	Interval time.Duration
}

// Start implements manager.Runnable.
func (r *LocalCapacityRunnable) Start(ctx context.Context) error {
	interval := r.Interval
	if interval <= 0 {
		interval = platformv1alpha1.DefaultCapacityRefreshInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	_ = EnsureLocalLedger(ctx, r.Client)
	r.refresh(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			r.refresh(ctx)
		}
	}
}

func (r *LocalCapacityRunnable) refresh(ctx context.Context) {
	_ = EnsureLocalLedger(ctx, r.Client)
	ledger := &platformv1alpha1.ClusterCapacityLedger{}
	if err := r.Client.Get(ctx, client.ObjectKey{Name: platformv1alpha1.LocalClusterName}, ledger); err != nil {
		return
	}
	now := time.Now().UTC()
	st := ledger.Status.Capacity
	if st == nil {
		st = &platformv1alpha1.ClusterCapacityStatus{}
	}
	snap, err := capacity.Discover(ctx, r.Client, now)
	if err != nil {
		st.TelemetryError = err.Error()
		st.Stale = true
		st.SchedulabilityGuaranteed = false
	} else {
		capacity.ApplyToStatus(st, snap, now, platformv1alpha1.DefaultCapacityStaleAfter)
	}
	ledger.Status.Capacity = st
	_ = r.Client.Status().Update(ctx, ledger)
}

// NeedLeaderElection ensures only the leader refreshes local telemetry.
func (r *LocalCapacityRunnable) NeedLeaderElection() bool { return true }

// SetupWithManager registers the capacity ledger controller.
func (r *ClusterCapacityReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.ClusterCapacityLedger{}).
		Named("clustercapacity").
		Complete(r)
}
