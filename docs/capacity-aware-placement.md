# Capacity-aware multi-cluster placement

KubeLease places temporary environments onto registered `ClusterTarget`
clusters. Phase 4 adds estimated capacity discovery, scored placement
strategies, and transactional environment-budget reservations.

This does **not** replace the Kubernetes Pod scheduler. Capacity figures are
estimates from Node allocatable and Pod requests. They never guarantee that a
future Pod will schedule.

## Capacity discovery

The controller periodically records, per cluster:

- Ready-node CPU and memory allocatable
- Non-terminal Pod CPU and memory requests
- Active and Suspended EnvironmentLease counts
- Cluster health and connectivity
- Reservation occupancy from `ClusterCapacityLedger`

Refresh interval defaults to 30s (`ClusterTarget.spec.capacityRefreshInterval`).
Telemetry older than `capacityStaleAfter` (default 90s) is marked stale.

If the remote API is unreachable, the last sample is retained and marked stale.
Capacity-aware strategies refuse stale targets.

## Placement

Hard constraints run before scoring:

1. ClusterTarget enabled, Ready, and not deleting
2. Lease and policy label selectors
3. Environment budget (`maxActiveLeases`) including ledger reservations
4. Optional CPU/memory `capacityBudget`
5. Fresh telemetry when a capacity-aware strategy is selected
6. Estimated remaining CPU/memory when the lease declares quota requests

Strategies:

| Strategy | Behavior |
|---|---|
| `StableHash` (default) | Historical deterministic hash of lease UID |
| `Balanced` | Highest remaining estimated headroom |
| `LeastAllocated` | Lowest estimated utilization |
| `Weighted` | Headroom × `ClusterTarget.spec.placementWeight` |
| `RegionPreferred` | Prefer `preferredRegion`, then headroom |

Ties break by ClusterTarget name. After a Namespace exists, placement is sticky
and KubeLease never migrates the environment.

## Reservations

Concurrent lease reconciles reserve capacity on a cluster-scoped
`ClusterCapacityLedger` using optimistic concurrency (`resourceVersion`).

- Suspended environments keep a lease slot but release CPU/memory reservations
- Failed provisioning without a Namespace releases the hold
- Controller restart reloads reservations from the ledger
- Orphaned reservations are garbage-collected

## Hibernation

Suspension releases estimated Pod requests. Resume revalidates capacity on the
**same** cluster. If capacity is insufficient, the lease stays Suspended with
`ResumeCapacityInsufficient`. KubeLease does not migrate the environment.

## CLI

```bash
kubectl kubelease cluster capacity
kubectl kubelease placement explain payment-pr
```

`placement explain` reports candidate clusters, rejected constraints, scores,
and the selection reason.

## Compatibility

Leases that omit `placement.strategy` keep StableHash behavior. `clusterRef`
and placement selectors remain mutually exclusive. Local placement (no
`clusterRef` / `placement`) is unchanged.

See [ADR 0003](adr/0003-capacity-aware-placement.md).
