# Examples

Small, runnable manifests. Prefer `kubectl apply --dry-run=client -f` first.

| File | Topic |
|---|---|
| [01-basic.yaml](01-basic.yaml) | Minimal lease |
| [02-resource-limits.yaml](02-resource-limits.yaml) | Quota / LimitRange / NetworkPolicy |
| [03-policy.yaml](03-policy.yaml) | Policy + lease |
| [04-idle-expiration.yaml](04-idle-expiration.yaml) | idleTTL |
| [05-multicluster.yaml](05-multicluster.yaml) | Placement selector |
| [06-github-preview.yaml](06-github-preview.yaml) | PR-shaped lease |
| [07-notifications.yaml](07-notifications.yaml) | Honest note — outbound notifications are roadmap |
| [08-hibernation.yaml](08-hibernation.yaml) | Opt-in suspend/resume |
| [09-pr-preview-template.yaml](09-pr-preview-template.yaml) | PR preview template |
| [10-backend-sandbox-template.yaml](10-backend-sandbox-template.yaml) | Developer sandbox template |
| [11-ci-integration-template.yaml](11-ci-integration-template.yaml) | CI integration template |
| [12-constrained-template.yaml](12-constrained-template.yaml) | Resource-constrained template |

Also see [`config/samples/`](../config/samples/).
