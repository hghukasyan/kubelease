# Hibernation and resume

Hibernation pauses compute for an inactive environment **without deleting** the
Namespace, PVCs, Secrets, or configuration. It is opt-in and implemented inside
the existing `EnvironmentLease` reconciler.

See the design record: [ADR 0001](adr/0001-hibernation-and-resume.md).

## Enable

```yaml
apiVersion: platform.kubelease.io/v1alpha1
kind: EnvironmentLease
metadata:
  name: preview-hibernate
spec:
  ttl: 8h
  maxTTL: 72h
  namespace:
    generateName: preview-
  suspension:
    idleAfter: 30m            # optional auto-suspend
    resumeStrategy: Manual    # Manual | OnActivity
    desiredState: Active      # CLI suspend/resume patches this
```

Only Deployments annotated `kubelease.io/suspend: "true"` are eligible.
Unannotated Deployments, StatefulSets, Jobs, PVCs, and Secrets are left alone.

Optional `workloadSelector` further restricts eligible Deployments.

## CLI

```bash
kubectl kubelease suspend preview-hibernate --wait
kubectl kubelease resume preview-hibernate --wait
```

`suspend` / `resume` never extend `ttl` or `maxTTL`.

## Lifecycle

```text
Active → Suspending → Suspended → Resuming → Active
```

Expiration (`ttl`, `idleTTL`, `maxTTL`, delete) always wins. A Suspended
environment still expires and is cleaned up.

## Safety

Suspension is blocked, with `Suspended=False` and an explanatory Condition, when:

- no opted-in Deployments match
- an HPA targets an opted-in Deployment
- GitOps ownership is detected (Argo CD / Flux labels or annotations)
- the Deployment has ownerReferences
- an unsupported kind is annotated for suspend

Original replica counts and Deployment UIDs are stored on
`status.suspension` **before** any scale-down. Resume restores replicas only
when the live UID still matches.

## Metrics

| Metric | Meaning |
|---|---|
| `kubelease_suspended_environments` | Current Suspended lease count |
| `kubelease_suspension_duration_seconds` | Suspend latency |
| `kubelease_resume_duration_seconds` | Resume latency |
| `kubelease_suspension_estimated_released_cpu_requests` | Sum of snapshotted CPU **requests** |
| `kubelease_suspension_estimated_released_memory_requests_bytes` | Sum of snapshotted memory **requests** |
| `kubelease_suspension_failures_total` / `kubelease_resume_failures_total` | Failures |

Released-request gauges are Kubernetes resource estimates. They are **not**
financial savings.

## Kind demo

```bash
make demo-hibernation
```

The script suspends an environment, restarts the controller, resumes, then
waits for `maxTTL` expiration.
