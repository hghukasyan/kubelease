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
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

type countingClient struct {
	client.Client
	lists atomic.Int64
	gets  atomic.Int64
}

func (c *countingClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	c.lists.Add(1)
	return c.Client.List(ctx, list, opts...)
}

func (c *countingClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.gets.Add(1)
	return c.Client.Get(ctx, key, obj, opts...)
}

func benchHub(b *testing.B, n int) (client.Client, *platformv1alpha1.EnvironmentLease) {
	b.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = platformv1alpha1.AddToScheme(s)
	objs := make([]client.Object, 0, n)
	now := metav1.Now()
	for i := 0; i < n; i++ {
		t := readyTarget(fmt.Sprintf("cluster-%04d", i), map[string]string{
			"kubelease.io/tier":   "dev",
			"kubelease.io/region": "us-east",
		}, nil, int32(i%7))
		t.Status.Capacity.ObservedAt = &now
		objs = append(objs, t)
	}
	hub := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "bench", UID: "bench-uid"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
				Strategy: platformv1alpha1.PlacementStrategyBalanced,
			},
		},
	}
	return hub, leaseObj
}

func benchmarkDecide(b *testing.B, n int) {
	hub, leaseObj := benchHub(b, n)
	cc := &countingClient{Client: hub}
	opts := Options{Now: time.Now().UTC()}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, err := Decide(context.Background(), cc, leaseObj, nil, opts)
		if err != nil || d.Pending || d.ClusterName == "" {
			b.Fatalf("decide: %+v %v", d, err)
		}
	}
	b.StopTimer()
	calls := cc.lists.Load() + cc.gets.Load()
	b.ReportMetric(float64(calls)/float64(b.N), "k8s_calls/op")
}

func BenchmarkDecide10(b *testing.B)   { benchmarkDecide(b, 10) }
func BenchmarkDecide100(b *testing.B)  { benchmarkDecide(b, 100) }
func BenchmarkDecide1000(b *testing.B) { benchmarkDecide(b, 1000) }
