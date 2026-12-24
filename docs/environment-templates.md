# Environment templates

`EnvironmentTemplate` is a cluster-scoped blueprint for ephemeral environments.
Developers and CI instantiate a template with `spec.templateRef` instead of
copying namespace, quota, and lifecycle settings onto every lease.

```bash
kubectl kubelease create payment-pr-123 \
  --template backend-preview \
  --ttl 4h
```

## What a template can define

- Default TTL and maximum TTL
- Renewal, idle expiration, warnings
- Hibernation defaults (`suspension`)
- ResourceQuota and LimitRange
- NetworkPolicy default-deny
- Approved namespace labels and annotations
- Placement preferences (`clusterRef` or `placement`)
- Policy references
- Allowed lease overrides
- Access mode (`Public` or `Restricted`)

Templates cannot embed Secrets, shell commands, or arbitrary cluster-scoped
resources.

## Resolution order

1. Controller defaults
2. Template defaults
3. Permitted lease overrides
4. EnvironmentLeasePolicy hard constraints

See [ADR 0002](adr/0002-environment-template-resolution.md).

## Snapshot stability

The controller stores `status.resolvedTemplate` on first successful resolution.
Updating the template later does not mutate an already resolved lease.
Policy, TTL, and ownership checks remain authoritative for the lease lifetime.

## CLI

```bash
kubectl kubelease template list
kubectl kubelease template get backend-preview
kubectl kubelease template validate -f examples/09-pr-preview-template.yaml
kubectl kubelease create payment-pr-123 --template backend-preview --ttl 4h
```

`template validate` never creates or modifies cluster resources.

## Access

See [environment-template-security.md](environment-template-security.md).
