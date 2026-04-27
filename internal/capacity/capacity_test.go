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

package capacity

import (
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = platformv1alpha1.AddToScheme(s)
	return s
}

func TestDiscoverAllocatableAndRequests(t *testing.T) {
	s := testScheme(t)
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "n1"},
		Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("2"),
				corev1.ResourceMemory: resource.MustParse("4Gi"),
			},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "ns"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: "c",
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("250m"),
						corev1.ResourceMemory: resource.MustParse("128Mi"),
					},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(node, pod).Build()
	snap, err := Discover(t.Context(), c, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if snap.AllocatableCPU.String() != "2" {
		t.Fatalf("cpu %s", snap.AllocatableCPU.String())
	}
	if snap.RequestedCPU.MilliValue() != 250 {
		t.Fatalf("requested %s", snap.RequestedCPU.String())
	}
}

func TestStaleDetection(t *testing.T) {
	now := time.Now().UTC()
	snap := Snapshot{ObservedAt: now.Add(-2 * time.Minute)}
	if !IsStale(snap, now, 90*time.Second) {
		t.Fatal("expected stale")
	}
	if IsStale(Snapshot{ObservedAt: now}, now, 90*time.Second) {
		t.Fatal("expected fresh")
	}
}

func TestReserveConcurrentBudget(t *testing.T) {
	s := testScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).Build()
	max := int32(1)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := Reserve(t.Context(), c, ReserveRequest{
				ClusterName: "east",
				LeaseName:   "lease-" + string(rune('a'+i)),
				LeaseUID:    "uid-" + string(rune('a'+i)),
				Demand:      Demand{Slots: 1},
				Budget:      Budget{MaxActiveLeases: &max},
				Now:         time.Now().UTC(),
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("expected 1 successful reservation, got %d", ok)
	}
}

func TestReserveIdempotentAndRelease(t *testing.T) {
	s := testScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).Build()
	req := ReserveRequest{
		ClusterName: "east",
		LeaseName:   "l1",
		LeaseUID:    "uid-1",
		Demand:      Demand{CPU: resource.MustParse("100m"), Slots: 1},
		Now:         time.Now().UTC(),
	}
	if err := Reserve(t.Context(), c, req); err != nil {
		t.Fatal(err)
	}
	if err := Reserve(t.Context(), c, req); err != nil {
		t.Fatal(err)
	}
	totals, err := LoadTotals(t.Context(), c, "east")
	if err != nil || totals.Leases != 1 {
		t.Fatalf("totals %+v %v", totals, err)
	}
	if err := Release(t.Context(), c, "east", "uid-1"); err != nil {
		t.Fatal(err)
	}
	totals, _ = LoadTotals(t.Context(), c, "east")
	if totals.Leases != 0 {
		t.Fatalf("expected release, got %+v", totals)
	}
}

func TestCollectOrphans(t *testing.T) {
	s := testScheme(t)
	ledger := &platformv1alpha1.ClusterCapacityLedger{
		ObjectMeta: metav1.ObjectMeta{Name: "east"},
		Spec: platformv1alpha1.ClusterCapacityLedgerSpec{
			ClusterName: "east",
			Reservations: []platformv1alpha1.CapacityReservation{{
				LeaseName: "gone",
				LeaseUID:  "uid-gone",
				Phase:     platformv1alpha1.ReservationPhaseReserved,
				Slots:     1,
			}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(ledger).Build()
	n, err := CollectOrphans(t.Context(), c, ledger)
	if err != nil || n != 1 {
		t.Fatalf("removed=%d err=%v", n, err)
	}
}
