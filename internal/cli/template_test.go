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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildLeaseFromTemplateOmitsCLIDefaults(t *testing.T) {
	t.Parallel()
	leaseObj, err := BuildLease("payment-pr-123", &createOptions{
		template:     "backend-preview",
		ttl:          8 * time.Hour,
		renewable:    true,
		generateName: "preview-",
		wait:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if leaseObj.Spec.TemplateRef == nil || leaseObj.Spec.TemplateRef.Name != "backend-preview" {
		t.Fatal("expected templateRef")
	}
	if leaseObj.Spec.TTL != nil {
		t.Fatalf("template create must not stamp default ttl, got %v", leaseObj.Spec.TTL)
	}
	if leaseObj.Spec.Renewable != nil {
		t.Fatal("template create must not stamp default renewable")
	}
	if leaseObj.Spec.Namespace.GenerateName != "" {
		t.Fatal("template create must not stamp default generateName")
	}
}

func TestBuildLeaseFromTemplateHonorsExplicitTTL(t *testing.T) {
	t.Parallel()
	leaseObj, err := BuildLease("payment-pr-123", &createOptions{
		template: "backend-preview",
		ttl:      4 * time.Hour,
		ttlSet:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if leaseObj.Spec.TTL == nil || leaseObj.Spec.TTL.Duration != 4*time.Hour {
		t.Fatalf("ttl=%v", leaseObj.Spec.TTL)
	}
}

func TestTemplateValidateDoesNotRequireCluster(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "tmpl.yaml")
	content := []byte(`apiVersion: platform.kubelease.io/v1alpha1
kind: EnvironmentTemplate
metadata:
  name: backend-preview
spec:
  ttl: 8h
  maxTTL: 72h
  namespace:
    generateName: preview-
`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runTemplateValidate(path, &GlobalFlags{}); err != nil {
		t.Fatal(err)
	}
}
