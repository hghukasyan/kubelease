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

package placement

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func scheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = platformv1alpha1.AddToScheme(s)
	return s
}

func TestDecide_LeastAllocated(t *testing.T) {
	s := scheme(t)
	a := readyTarget("aaa-east", map[string]string{"kubelease.io/region": "us-east"}, nil, 0)
	b := readyTarget("bbb-east", map[string]string{"kubelease.io/region": "us-east"}, nil, 0)
	now := metav1.Now()
	allocCPU := parseQty("4")
	allocMem := parseQty("8Gi")
	a.Status.Capacity.AllocatableCPU = &allocCPU
	a.Status.Capacity.AllocatableMemory = &allocMem
	busyCPU := parseQty("3")
	busyMem := parseQty("6Gi")
	a.Status.Capacity.RequestedCPU = &busyCPU
	a.Status.Capacity.RequestedMemory = &busyMem
	a.Status.Capacity.ObservedAt = &now
	idleCPU := parseQty("500m")
	idleMem := parseQty("1Gi")
	b.Status.Capacity.AllocatableCPU = &allocCPU
	b.Status.Capacity.AllocatableMemory = &allocMem
	b.Status.Capacity.RequestedCPU = &idleCPU
	b.Status.Capacity.RequestedMemory = &idleMem
	b.Status.Capacity.ObservedAt = &now
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(a, b).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/region": "us-east"}},
				Strategy: platformv1alpha1.PlacementStrategyLeastAllocated,
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{Now: now.Time})
	if err != nil || d.ClusterName != "bbb-east" {
		t.Fatalf("got %+v err=%v", d, err)
	}
}

func TestDecide_StaleRejectedForBalanced(t *testing.T) {
	s := scheme(t)
	stale := readyTarget("stale", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	fresh := readyTarget("fresh", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	old := metav1.NewTime(metav1.Now().Add(-10 * time.Minute))
	now := metav1.Now()
	stale.Status.Capacity.ObservedAt = &old
	stale.Status.Capacity.Stale = true
	fresh.Status.Capacity.ObservedAt = &now
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(stale, fresh).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
				Strategy: platformv1alpha1.PlacementStrategyBalanced,
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{Now: now.Time})
	if err != nil || d.ClusterName != "fresh" {
		t.Fatalf("got %+v err=%v", d, err)
	}
}

func TestDecide_RegionPreferredTieBreak(t *testing.T) {
	s := scheme(t)
	now := metav1.Now()
	west := readyTarget("west-b", map[string]string{"kubelease.io/region": "us-west", "kubelease.io/tier": "dev"}, nil, 0)
	eastA := readyTarget("east-a", map[string]string{"kubelease.io/region": "us-east", "kubelease.io/tier": "dev"}, nil, 0)
	eastB := readyTarget("east-b", map[string]string{"kubelease.io/region": "us-east", "kubelease.io/tier": "dev"}, nil, 0)
	west.Status.Capacity.ObservedAt = &now
	eastA.Status.Capacity.ObservedAt = &now
	eastB.Status.Capacity.ObservedAt = &now
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(west, eastA, eastB).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector:        &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
				Strategy:        platformv1alpha1.PlacementStrategyRegionPreferred,
				PreferredRegion: "us-east",
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{Now: now.Time})
	if err != nil || d.ClusterName != "east-a" {
		t.Fatalf("expected east-a tie-break, got %+v err=%v", d, err)
	}
}

func TestDecide_Weighted(t *testing.T) {
	s := scheme(t)
	now := metav1.Now()
	low := readyTarget("low", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	high := readyTarget("high", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	low.Status.Capacity.ObservedAt = &now
	high.Status.Capacity.ObservedAt = &now
	wLow := int32(10)
	wHigh := int32(400)
	low.Spec.PlacementWeight = &wLow
	high.Spec.PlacementWeight = &wHigh
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(low, high).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
				Strategy: platformv1alpha1.PlacementStrategyWeighted,
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{Now: now.Time})
	if err != nil || d.ClusterName != "high" {
		t.Fatalf("got %+v err=%v", d, err)
	}
}

func parseQty(s string) resource.Quantity {
	return resource.MustParse(s)
}

func readyTarget(name string, labels map[string]string, max *int32, active int32) *platformv1alpha1.ClusterTarget {
	t := &platformv1alpha1.ClusterTarget{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Spec: platformv1alpha1.ClusterTargetSpec{
			Credentials: platformv1alpha1.ClusterCredentials{
				SecretRef: platformv1alpha1.SecretKeySelector{Name: "k", Namespace: "ns"},
			},
			MaxActiveLeases: max,
		},
		Status: platformv1alpha1.ClusterTargetStatus{
			Capacity: &platformv1alpha1.ClusterCapacityStatus{ActiveLeases: active, MaxLeases: max},
			Conditions: []metav1.Condition{{
				Type:   platformv1alpha1.ClusterTargetConditionReady,
				Status: metav1.ConditionTrue,
				Reason: platformv1alpha1.ReasonClusterReachable,
			}},
		},
	}
	return t
}

func TestValidateExclusive(t *testing.T) {
	err := ValidateExclusive(platformv1alpha1.EnvironmentLeaseSpec{
		ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "a"},
		Placement:  &platformv1alpha1.PlacementSpec{},
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestDecide_ClusterRef(t *testing.T) {
	s := scheme(t)
	target := readyTarget("dev-east", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(target).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l1", UID: "uid-1"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "dev-east"},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d.ClusterName != "dev-east" || d.Pending {
		t.Fatalf("got %+v err=%v", d, err)
	}
}

func TestDecide_SelectorStable(t *testing.T) {
	s := scheme(t)
	a := readyTarget("aaa-east", map[string]string{"kubelease.io/region": "us-east", "kubelease.io/tier": "dev"}, nil, 0)
	b := readyTarget("bbb-east", map[string]string{"kubelease.io/region": "us-east", "kubelease.io/tier": "dev"}, nil, 0)
	c := readyTarget("ccc-west", map[string]string{"kubelease.io/region": "us-west", "kubelease.io/tier": "dev"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(a, b, c).Build()

	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "payment-pr", UID: "stable-uid-xyz"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"kubelease.io/region": "us-east",
					"kubelease.io/tier":   "dev",
				}},
			},
		},
	}
	d1, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d1.Pending {
		t.Fatalf("%+v %v", d1, err)
	}
	d2, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d2.ClusterName != d1.ClusterName {
		t.Fatalf("unstable: %s vs %s", d1.ClusterName, d2.ClusterName)
	}
	if d1.ClusterName != "aaa-east" && d1.ClusterName != "bbb-east" {
		t.Fatalf("unexpected pick %s", d1.ClusterName)
	}
}

func TestDecide_NoMatchPending(t *testing.T) {
	s := scheme(t)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(
		readyTarget("prod", map[string]string{"kubelease.io/tier": "prod"}, nil, 0),
	).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || !d.Pending {
		t.Fatalf("expected pending, got %+v err=%v", d, err)
	}
}

func TestDecide_DisabledExcluded(t *testing.T) {
	s := scheme(t)
	enabled := false
	tOff := readyTarget("off", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	tOff.Spec.Enabled = &enabled
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(tOff).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || !d.Pending {
		t.Fatalf("expected pending, got %+v", d)
	}
}

func TestDecide_SoftCapacity(t *testing.T) {
	s := scheme(t)
	max := int32(1)
	full := readyTarget("full", map[string]string{"kubelease.io/tier": "dev"}, &max, 1)
	ok := readyTarget("ok", map[string]string{"kubelease.io/tier": "dev"}, &max, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(full, ok).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{
		ActiveLeaseCounts: map[string]int32{"full": 1, "ok": 0},
	})
	if err != nil || d.ClusterName != "ok" {
		t.Fatalf("got %+v err=%v", d, err)
	}
}

func TestDecide_PolicyRestrictsClusterRef(t *testing.T) {
	s := scheme(t)
	prod := readyTarget("prod", map[string]string{"kubelease.io/tier": "prod"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(prod).Build()
	pol := &platformv1alpha1.EnvironmentLeasePolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-only"},
		Spec: platformv1alpha1.EnvironmentLeasePolicySpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
	}
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "prod"},
		},
	}
	_, err := Decide(t.Context(), hub, leaseObj, pol, Options{})
	if err == nil {
		t.Fatal("expected policy violation")
	}
}

func TestDecide_StickyNoMigration(t *testing.T) {
	s := scheme(t)
	// Selected target is no longer Ready, but Namespace already exists.
	bad := readyTarget("dev-east", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	bad.Status.Conditions = []metav1.Condition{{
		Type:   platformv1alpha1.ClusterTargetConditionReady,
		Status: metav1.ConditionFalse,
		Reason: platformv1alpha1.ReasonClusterUnreachable,
	}}
	other := readyTarget("dev-west", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(bad, other).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Namespace: "preview-1",
			Cluster:   &platformv1alpha1.ClusterStatus{Name: "dev-east"},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d.ClusterName != "dev-east" {
		t.Fatalf("expected sticky dev-east, got %+v err=%v", d, err)
	}
}

func TestDecide_StickyIgnoresMutatedClusterRef(t *testing.T) {
	s := scheme(t)
	east := readyTarget("east-a", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	west := readyTarget("west-b", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(east, west).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			ClusterRef: &platformv1alpha1.LocalObjectReference{Name: "west-b"},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Namespace: "preview-1",
			Cluster:   &platformv1alpha1.ClusterStatus{Name: "east-a"},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d.ClusterName != "east-a" {
		t.Fatalf("expected sticky east-a after clusterRef mutation, got %+v err=%v", d, err)
	}
}

func TestDecide_ReselectBeforeProvision(t *testing.T) {
	s := scheme(t)
	bad := readyTarget("dev-east", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	bad.Status.Conditions[0].Status = metav1.ConditionFalse
	good := readyTarget("dev-west", map[string]string{"kubelease.io/tier": "dev"}, nil, 0)
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(bad, good).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Cluster: &platformv1alpha1.ClusterStatus{Name: "dev-east"},
		},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d.ClusterName != "dev-west" || !d.Reselected {
		t.Fatalf("expected reselect west, got %+v err=%v", d, err)
	}
}

func TestDecide_LocalFallback(t *testing.T) {
	s := scheme(t)
	hub := fake.NewClientBuilder().WithScheme(s).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "l", UID: "u"},
	}
	d, err := Decide(t.Context(), hub, leaseObj, nil, Options{})
	if err != nil || d.ClusterName != platformv1alpha1.LocalClusterName {
		t.Fatalf("got %+v err=%v", d, err)
	}
}
