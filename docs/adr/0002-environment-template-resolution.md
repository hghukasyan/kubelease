# ADR 0002: Deterministic environment template resolution

- Status: Accepted
- Date: 2026-12-24
- Context: Platform teams need reusable environment blueprints. Copying TTL,
  quota, NetworkPolicy, and hibernation settings onto every EnvironmentLease
  drifts quickly and makes policy bypass easier. Templates must not silently
  rewrite environments that are already provisioned.

## Decision

Introduce cluster-scoped `EnvironmentTemplate` and optional
`EnvironmentLease.spec.templateRef`.

Configuration is resolved by a typed Go engine, not YAML merge:

1. Controller defaults
2. EnvironmentTemplate defaults
3. Explicitly permitted lease overrides
4. Mandatory EnvironmentLeasePolicy constraints

Policies remain authoritative and are re-evaluated on every reconcile.
Unset pointer fields stay distinct from explicit zero/false values.

## Snapshot

The first successful resolution persists `status.resolvedTemplate`:

- template name
- template UID
- template generation
- resolved configuration hash
- resolution timestamp
- frozen resolved spec

Later template edits, deletion, or recreation with the same name do not change
the frozen provisioning configuration. Controller restart reuses the snapshot.

TTL and security constraints stay live: a newly restrictive policy can still
fail the lease with `PolicyViolation`.

## Compatibility

Leases without `templateRef` follow the pre-template reconcile path unchanged.

## Consequences

- Controller RBAC gains get/list/watch on EnvironmentTemplates only.
- Status stores one bounded snapshot; metrics use result/reason enums, never
  template or lease names.
