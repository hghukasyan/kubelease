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

package sourcewebhook

import (
	"context"
	"fmt"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

const (
	// GitHubDeliveryConfigMap stores processed X-GitHub-Delivery IDs so
	// signed webhook replays remain idempotent after the lease is deleted.
	GitHubDeliveryConfigMap = "kubelease-github-deliveries"

	githubDeliveryTTL     = 7 * 24 * time.Hour
	githubDeliveryMaxKeys = 4000
)

func (s *Server) githubDeliverySeen(ctx context.Context, deliveryID string) (bool, error) {
	if s.GitHubDeliveryNamespace == "" || deliveryID == "" {
		return false, nil
	}
	cm := &corev1.ConfigMap{}
	err := s.Client.Get(ctx, types.NamespacedName{
		Namespace: s.GitHubDeliveryNamespace,
		Name:      GitHubDeliveryConfigMap,
	}, cm)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get github delivery ledger: %w", err)
	}
	if cm.Data == nil {
		return false, nil
	}
	_, ok := cm.Data[deliveryID]
	return ok, nil
}

func (s *Server) recordGitHubDelivery(ctx context.Context, deliveryID string) error {
	if s.GitHubDeliveryNamespace == "" || deliveryID == "" {
		return nil
	}
	now := s.clock().Now().UTC()
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		cm := &corev1.ConfigMap{}
		key := types.NamespacedName{Namespace: s.GitHubDeliveryNamespace, Name: GitHubDeliveryConfigMap}
		err := s.Client.Get(ctx, key, cm)
		if apierrors.IsNotFound(err) {
			cm = &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      GitHubDeliveryConfigMap,
					Namespace: s.GitHubDeliveryNamespace,
					Labels: map[string]string{
						"app.kubernetes.io/name":       "kubelease",
						"app.kubernetes.io/component":  "webhook",
						"app.kubernetes.io/managed-by": "kubelease",
					},
				},
				Data: map[string]string{deliveryID: strconv.FormatInt(now.Unix(), 10)},
			}
			if createErr := s.Client.Create(ctx, cm); createErr != nil {
				if apierrors.IsAlreadyExists(createErr) {
					return apierrors.NewConflict(corev1.Resource("configmaps"), GitHubDeliveryConfigMap, createErr)
				}
				return createErr
			}
			return nil
		}
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		if _, exists := cm.Data[deliveryID]; exists {
			return nil
		}
		cm.Data[deliveryID] = strconv.FormatInt(now.Unix(), 10)
		pruneGitHubDeliveries(cm.Data, now)
		return s.Client.Update(ctx, cm)
	})
}

func pruneGitHubDeliveries(data map[string]string, now time.Time) {
	cutoff := now.Add(-githubDeliveryTTL).Unix()
	for id, raw := range data {
		ts, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ts < cutoff {
			delete(data, id)
		}
	}
	if len(data) <= githubDeliveryMaxKeys {
		return
	}
	type kv struct {
		id string
		ts int64
	}
	items := make([]kv, 0, len(data))
	for id, raw := range data {
		ts, _ := strconv.ParseInt(raw, 10, 64)
		items = append(items, kv{id: id, ts: ts})
	}
	// Drop oldest extras. Small n; insertion sort is fine.
	for i := 1; i < len(items); i++ {
		j := i
		for j > 0 && items[j-1].ts > items[j].ts {
			items[j-1], items[j] = items[j], items[j-1]
			j--
		}
	}
	drop := len(items) - githubDeliveryMaxKeys
	for i := 0; i < drop; i++ {
		delete(data, items[i].id)
	}
}
