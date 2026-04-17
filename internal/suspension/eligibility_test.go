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

package suspension

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

func optedDeploy(name string) appsv1.Deployment {
	return appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			UID:         types.UID("uid-" + name),
			Annotations: map[string]string{platformv1alpha1.AnnotationSuspendOptIn: "true"},
			Labels:      map[string]string{"app": name},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr.To(int32(2)),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "app",
						Image: "nginx",
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("100m"),
								corev1.ResourceMemory: resource.MustParse("128Mi"),
							},
						},
					}},
				},
			},
		},
	}
}

func TestBuildPlanIgnoresUnannotatedAndBlocksHPA(t *testing.T) {
	t.Parallel()
	plain := optedDeploy("plain")
	plain.Annotations = nil
	opted := optedDeploy("web")

	plan, err := BuildPlan(Inventory{Deployments: []appsv1.Deployment{plain, opted}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Deployments) != 1 || plan.Deployments[0].Name != "web" {
		t.Fatalf("plan = %+v", plan.Deployments)
	}

	_, err = BuildPlan(Inventory{
		Deployments: []appsv1.Deployment{opted},
		HPAs: []autoscalingv2.HorizontalPodAutoscaler{{
			ObjectMeta: metav1.ObjectMeta{Name: "web"},
			Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
				ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{Kind: "Deployment", Name: "web"},
			},
		}},
	}, nil)
	if err == nil {
		t.Fatal("expected HPA block")
	}
	be, ok := err.(*BlockError)
	if !ok || be.Reason != platformv1alpha1.ReasonSuspensionBlocked {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildPlanBlocksGitOpsAndStatefulSet(t *testing.T) {
	t.Parallel()
	d := optedDeploy("web")
	d.Annotations["argocd.argoproj.io/tracking-id"] = "app:ns/web"
	if _, err := BuildPlan(Inventory{Deployments: []appsv1.Deployment{d}}, nil); err == nil {
		t.Fatal("expected GitOps block")
	}

	sts := appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{
		Name:        "db",
		Annotations: map[string]string{platformv1alpha1.AnnotationSuspendOptIn: "true"},
	}}
	if _, err := BuildPlan(Inventory{
		Deployments:  []appsv1.Deployment{optedDeploy("web")},
		StatefulSets: []appsv1.StatefulSet{sts},
	}, nil); err == nil {
		t.Fatal("expected unsupported workload block")
	}
}

func TestEstimateAndSnapshotPreservesReplicas(t *testing.T) {
	t.Parallel()
	d := optedDeploy("web")
	est := EstimateDeploymentRequests(&d)
	if est.CPU.String() != "200m" {
		t.Fatalf("cpu = %s", est.CPU.String())
	}
	if est.Memory.String() != "256Mi" {
		t.Fatalf("memory = %s", est.Memory.String())
	}

	plan := Plan{Deployments: []appsv1.Deployment{d}}
	first := SnapshotWorkloads(plan, nil)
	if first[0].Replicas != 2 {
		t.Fatalf("replicas = %d", first[0].Replicas)
	}

	d.Spec.Replicas = ptr.To(int32(0))
	plan.Deployments[0] = d
	second := SnapshotWorkloads(plan, first)
	if second[0].Replicas != 2 {
		t.Fatalf("crash recovery overwrote original replicas: %d", second[0].Replicas)
	}
}
