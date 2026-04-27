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
	"sort"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
)

// ScoredCandidate is an eligible cluster plus its strategy score.
type ScoredCandidate struct {
	Name   string
	Score  int64
	Reason string
	View   clusterView
}

func scoreCandidates(
	views []clusterView,
	strategy platformv1alpha1.PlacementStrategy,
	region string,
) []ScoredCandidate {
	out := make([]ScoredCandidate, 0, len(views))
	for _, v := range views {
		c := ScoredCandidate{Name: v.Target.Name, View: v}
		switch strategy {
		case platformv1alpha1.PlacementStrategyLeastAllocated:
			c.Score = int64((1 - utilization(v)) * 1000)
			c.Reason = "least allocated estimated utilization"
		case platformv1alpha1.PlacementStrategyWeighted:
			c.Score = headroomScore(v) * int64(v.Target.Spec.Weight())
			c.Reason = "weighted remaining headroom"
		case platformv1alpha1.PlacementStrategyRegionPreferred:
			c.Score = headroomScore(v)
			if region != "" && clusterRegion(v.Target) == region {
				c.Score += 10000
				c.Reason = "preferred region"
			} else {
				c.Reason = "non-preferred region; remaining headroom"
			}
		case platformv1alpha1.PlacementStrategyBalanced:
			c.Score = headroomScore(v)
			c.Reason = "balanced remaining headroom"
		default:
			c.Score = 0
			c.Reason = "stable hash"
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func clusterRegion(t *platformv1alpha1.ClusterTarget) string {
	if t == nil {
		return ""
	}
	labels := t.SchedulingLabels()
	if v := labels["kubelease.io/region"]; v != "" {
		return v
	}
	return labels["region"]
}

func pickScored(scored []ScoredCandidate) string {
	if len(scored) == 0 {
		return ""
	}
	return scored[0].Name
}
