# ADR 0003: Capacity-aware placement, reservations, and failure recovery

- Status: Accepted
- Date: 2026-12-24
- Context: Multi-cluster placement previously filtered Ready ClusterTargets by
  label selectors and a **soft** `maxActiveLeases` count. Concurrent reconciles
  could oversubscribe that ceiling. Operators also lacked CPU/memory visibility
  and an explanation of why a cluster was chosen.

## Decision

Keep cluster placement in the KubeLease controller. Do not replace the
Kubernetes scheduler. Treat discovered CPU/memory as **estimates**.

### Scoring

Hard constraints (health, selectors, budgets, stale telemetry, estimated fit)
run first. Remaining candidates are scored:

- `StableHash` remains the default for backward compatibility
- `Balanced` and `LeastAllocated` use remaining estimated headroom
- `Weighted` multiplies headroom by `placementWeight`
- `RegionPreferred` adds a large bonus for the preferred region

Equal scores break by ClusterTarget name so decisions are deterministic.

### Reservations

Environment budgets are enforced with a cluster-scoped
`ClusterCapacityLedger`. Each EnvironmentLease holds at most one reservation.
Updates use Kubernetes optimistic concurrency. Two simultaneous creates cannot
both observe a free slot and both commit when `maxActiveLeases=1`.

### Failure recovery

- Controller restart: reservations are read back from the ledger; `Reserve` is
  idempotent for the same lease UID
- Failed provisioning with no Namespace: reservation is released
- Deleted or expired leases: reservation is released after cleanup
- Orphans (lease missing or UID mismatch): ledger reconciler garbage-collects
- Remote API failure: keep last telemetry, mark stale, refuse capacity-aware
  placement onto that target
- Resume: revalidate capacity on the sticky cluster; never migrate

## Consequences

- Controller RBAC gains list/watch on Nodes and Pods on the control cluster.
  Remote discovery uses ClusterTarget credentials.
- `maxActiveLeases` becomes a reserved budget rather than a best-effort count
  for remote placement.
- Status stores a bounded placement report for `kubectl kubelease placement explain`.
