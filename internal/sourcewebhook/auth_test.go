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

package sourcewebhook_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/hghukasyan/kubelease/internal/sourcewebhook"
)

func TestSecretTokenProviderReloadsRotatedSecret(t *testing.T) {
	t.Parallel()
	scheme := testScheme(t)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "webhook-token", Namespace: "kubelease-system"},
		Data:       map[string][]byte{"token": []byte("old-token")},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(secret).Build()
	p := &sourcewebhook.SecretTokenProvider{
		Client:    cl,
		Namespace: "kubelease-system",
		Name:      "webhook-token",
		Key:       "token",
	}
	got, err := p.Token(context.Background())
	if err != nil || got != "old-token" {
		t.Fatalf("first token=%q err=%v", got, err)
	}

	updated := secret.DeepCopy()
	updated.Data["token"] = []byte("new-token")
	if err := cl.Update(context.Background(), updated); err != nil {
		t.Fatal(err)
	}
	got, err = p.Token(context.Background())
	if err != nil || got != "new-token" {
		t.Fatalf("rotated token=%q err=%v", got, err)
	}
}
