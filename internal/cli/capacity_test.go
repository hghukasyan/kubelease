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
	"bytes"
	"io"
	"os"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func TestClusterCapacityAndPlacementExplain(t *testing.T) {
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = platformv1alpha1.AddToScheme(s)
	now := metav1.Now()
	target := &platformv1alpha1.ClusterTarget{
		ObjectMeta: metav1.ObjectMeta{Name: "east", Labels: map[string]string{"kubelease.io/tier": "dev"}},
		Spec: platformv1alpha1.ClusterTargetSpec{
			Credentials: platformv1alpha1.ClusterCredentials{
				SecretRef: platformv1alpha1.SecretKeySelector{Name: "k", Namespace: "ns"},
			},
		},
		Status: platformv1alpha1.ClusterTargetStatus{
			Capacity: &platformv1alpha1.ClusterCapacityStatus{ActiveLeases: 1, ObservedAt: &now},
			Conditions: []metav1.Condition{{
				Type: platformv1alpha1.ClusterTargetConditionReady, Status: metav1.ConditionTrue,
			}},
		},
	}
	leaseObj := &platformv1alpha1.EnvironmentLease{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", UID: "uid-demo"},
		Spec: platformv1alpha1.EnvironmentLeaseSpec{
			Placement: &platformv1alpha1.PlacementSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubelease.io/tier": "dev"}},
			},
		},
		Status: platformv1alpha1.EnvironmentLeaseStatus{
			Cluster: &platformv1alpha1.ClusterStatus{Name: "east"},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(target, leaseObj).Build()

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := runClusterCapacity(t.Context(), c, &GlobalFlags{})
	_ = w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	if !bytes.Contains(buf.Bytes(), []byte("east")) {
		t.Fatalf("capacity output: %s", buf.String())
	}

	r, w, _ = os.Pipe()
	os.Stdout = w
	err = runPlacementExplain(t.Context(), c, &GlobalFlags{}, "demo")
	_ = w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	_, _ = io.Copy(&buf, r)
	if !bytes.Contains(buf.Bytes(), []byte("east")) {
		t.Fatalf("explain output: %s", buf.String())
	}
	if !bytes.Contains(buf.Bytes(), []byte("Candidates:")) {
		t.Fatalf("explain missing candidates: %s", buf.String())
	}
}
