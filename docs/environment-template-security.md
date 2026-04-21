# Environment template security and authorization

## Trust boundary

EnvironmentLease, EnvironmentLeasePolicy, EnvironmentTemplate, and ClusterTarget
are cluster-scoped. Kubernetes RBAC is the identity boundary.

- Platform engineers create and update templates.
- Developers and CI create leases that reference approved templates.
- The controller may only **get/list/watch** templates.

A user-provided `spec.owner.team` or tenant label is **not** proof of identity.

## Fail-closed rules

- Missing `templateRef` target → `TemplateNotFound`
- Invalid template or disallowed override → `TemplateInvalid` / override rejection
- `access.mode=Restricted` without a valid selector → deny
- Restricted selector mismatch → deny
- Snapshot UID mismatch before provisioning → deny
- Policy violation after template merge → `PolicyViolation`

## Ownership spoofing

Templates and lease overrides cannot set:

- `app.kubernetes.io/managed-by`
- `kubelease.io/lease`
- `kubelease.io/*` annotation keys used for UID and cluster identity

The controller always stamps management labels and annotations after merge.

## Secrets and execution

Template validation rejects keys or values that look like passwords, tokens,
credentials, or PEM material. The API has no command, image, or script fields.

## Cross-tenant access

`spec.access.mode=Restricted` plus a lease label selector is an additional
gate for platform workflows that already stamp labels through a trusted
controller or admission path. Pair it with RBAC `resourceNames` on templates.
Do not treat the selector as authentication.
