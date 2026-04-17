# ADR 0001: Opt-in hibernation and resume

- Status: Accepted
- Date: 2026-12-24
- Context: KubeLease already owns environment lifetime (TTL, idle expiration,
  cleanup). Inactive development environments still consume CPU and memory until
  they expire. Developers should be able to pause compute without recreating
  Namespaces, PVCs, Secrets, or configuration.

## Decision

Hibernation is an **opt-in extension of the existing EnvironmentLease
reconcile loop**. There is no second controller, no separate CRD, and no
independent lifecycle engine. Suspension phases are additional values on
`status.phase`. Conditions remain authoritative.

Leases that omit `spec.suspension` keep today's behavior: Active / Expiring
until TTL, idle timeout, or deletion.

## Lifecycle state machine

Existing phases stay in place. Hibernation adds four transitions on a fully
provisioned environment:

```text
Pending → Provisioning → Active ⇄ Expiring
                              │
                              ▼
                         Suspending → Suspended → Resuming → Active
                              │            │           │
                              └────────────┴───────────┴──→ Expiring → Cleaning → Expired
```

Allowed transitions:

| From | To | Trigger |
|---|---|---|
| Active / Expiring | Suspending | Explicit suspend (`spec.suspension.desiredState=Suspended`) or `idleAfter` elapsed |
| Suspending | Suspended | Eligible Deployments scaled to 0 and snapshot persisted |
| Suspending | Active / Expiring | Safety check blocks suspension; no replicas changed |
| Suspended | Resuming | Explicit resume, or `resumeStrategy=OnActivity` after a heartbeat |
| Suspended | Expiring / Cleaning | Effective expiration (`ttl`, `idleTTL`, `maxTTL`, delete, source close) |
| Resuming | Active / Expiring | Snapshot UIDs restored or skipped with an explanatory condition |
| Resuming | Suspended | Resume blocked (target unavailable); snapshot retained |

Rules:

1. Expiration and deletion always win. Hibernation never extends `maxTTL`,
   never freezes `idleTTL`, and never delays cleanup.
2. `Expiring` remains a warning overlay on Active. A Suspended lease that
   enters the warning window keeps phase `Suspended` and sets
   `ConditionExpiring=True`.
3. `Ready` stays `True` while Suspended: the Namespace and durable state still
   exist. A new `Suspended` condition reports hibernation health.
4. `MarkReady` must not overwrite Suspending / Suspended / Resuming. Those
   phases are owned by the hibernation step that runs after provisioning
   inside the same `EnvironmentLeaseReconciler`.

Desired state lives in spec (Kubernetes-native). Observed replica snapshots
and timestamps live in status.

```yaml
spec:
  suspension:
    idleAfter: 30m                 # optional auto-suspend window
    resumeStrategy: Manual         # Manual | OnActivity
    desiredState: Active           # Active | Suspended  (CLI patches this)
    workloadSelector:              # optional extra filter
      matchLabels:
        app: web
```

Defaults when `spec.suspension` is set:

- `resumeStrategy`: `Manual`
- `desiredState`: `Active`
- `idleAfter` unset: only explicit suspend

`kubectl kubelease suspend` patches `desiredState=Suspended`.
`kubectl kubelease resume` patches `desiredState=Active`, sets
`spec.suspension.resumeAt`, and records activity so `idleAfter` does not
immediately re-suspend. After an idle auto-suspend, `desiredState` stays
`Active`; resume then requires `resumeAt` later than `suspendedAt`, unless
`resumeStrategy=OnActivity` and a heartbeat arrived after suspend.

## Ownership model

KubeLease still does **not** own developer workloads. It only **temporarily
scales** Deployments that have explicitly opted in.

Eligibility (all must hold):

1. Object is a `apps/v1` Deployment in the managed Namespace.
2. Annotation `kubelease.io/suspend: "true"`.
3. Matches `spec.suspension.workloadSelector` when that selector is set.
4. No conflicting controller owns replica count.

Never modified:

- StatefulSets, DaemonSets, Jobs, CronJobs, bare Pods, ReplicaSets
- Deployments without the opt-in annotation
- PVCs, Secrets, ConfigMaps, Services, Ingress, NetworkPolicy, Quota
- Any object in another Namespace

Conflict detection (block the whole suspension, change nothing):

| Conflict | Signal |
|---|---|
| HPA | `HorizontalPodAutoscaler.spec.scaleTargetRef` points at the Deployment |
| GitOps | Argo CD / Flux tracking labels or annotations on the Deployment |
| Other owner | Any `metadata.ownerReferences` on the Deployment |
| Unsupported kind with opt-in annotation | Recorded in the block message; still not scaled |

If any opted-in Deployment is unsafe, suspension is refused with
`ConditionSuspended=False`, reason `SuspensionBlocked`, and a message that
names the conflict. Partial scale-down is not allowed: either every eligible
Deployment is snapshotted and scaled, or none are.

Replica snapshots are stored on the lease, not as Deployment annotations, so
GitOps and users are not mutated beyond `spec.replicas`. Each snapshot records
name, UID, original replica count, and estimated CPU/memory **requests** at
suspend time. Estimates describe released Kubernetes requests. They are not
cost, billing, or financial savings.

## Failure-recovery strategy

Hibernation is level-based and idempotent, matching the rest of KubeLease.

### Persist before mutate

1. Run safety checks.
2. Write `status.suspension.workloads` and `phase=Suspending`.
3. Only then patch Deployment replicas to 0.
4. Set `phase=Suspended` after every snapshotted UID is at 0 (or gone).

A crash between steps 2 and 4 is recovered on the next reconcile: the snapshot
is already durable, so scale-down continues without re-reading live replica
counts (which may already be 0). Live counts must never overwrite a stored
original replica value.

### UID checks

On suspend retry and on resume, the controller `Get`s the Deployment by name:

- Missing: skip; record `WorkloadMissing`. Do not recreate.
- UID differs: skip; record `WorkloadUIDMismatch`. Do not scale the replacement.
- UID matches: apply the intended replica count (0 on suspend, snapshot on
  resume). Already-correct replicas are a no-op.

### External modification while Suspended

If a matching UID is scaled away from 0 by a human or another controller,
KubeLease sets `Degraded=True` / `SuspensionDrift` and does **not** fight the
change on a hot loop. Resume still restores the snapshotted replica count for
matching UIDs. Operators can resume or expire.

### Idempotency

- Suspend on an already Suspended lease re-applies 0 only for matching UIDs
  that drifted, unless drift handling above applies. Repeated suspend is safe.
- Resume on an Active lease with no snapshot is a no-op.
- Resume after a crash in `Resuming` continues from the retained snapshot.
- Snapshot is cleared only after resume finishes or the lease expires.

### Controller restart

`status.phase`, `status.suspension`, and `lastActivityAt` are the recovery
source of truth. After restart the existing reconciler recomputes expiration
first, then continues Suspending or Resuming if those phases (or a leftover
snapshot) are present.

### Expiration while hibernated

`IsExpired` is evaluated before any suspend/resume work. A Suspended
environment that hits `maxTTL` or effective expiration enters the existing
cleanup path and deletes the Namespace. Hibernation cannot keep an environment
past policy.

## API compatibility

- New spec/status fields are optional.
- New phase enum values are additive.
- Old controllers that do not understand hibernation will ignore unknown
  fields only after CRD upgrade; mixed-version is not supported. CRD and
  controller ship together, as today.
- CRD OpenAPI validation constrains enums, positive `idleAfter`, and
  `desiredState`.

## Non-goals (this change)

- Hibernating StatefulSets or pause-by-node-drain
- Checkpoint/restore of process memory
- Cost or dollar-savings reporting
- Automatically opting in every Deployment in a Namespace
- Bypassing HPA or GitOps by disabling those controllers

## Consequences

- Controller and remote kubeconfigs need Deployment patch and HPA read RBAC.
- Documentation must tell users to annotate Deployments and to keep GitOps
  from owning replica counts for hibernating preview apps.
- Metrics expose suspended count, suspend/resume latency, estimated released
  CPU/memory requests, and failure counters — never currency.
