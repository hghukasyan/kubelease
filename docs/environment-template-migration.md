# Template migration and compatibility

## Existing leases

Leases that omit `spec.templateRef` behave exactly as before:

- `spec.namespace` is still required by controller validation
- policy resolution is unchanged
- hibernation remains opt-in on the lease
- cleanup and ownership checks are unchanged

## CRD upgrade

Install the new `EnvironmentTemplate` CRD and the updated `EnvironmentLease`
CRD before rolling the controller. Mixed controller versions are not supported.

```bash
make install
```

Helm still does not own CRD lifecycle.

## Adopting templates

1. Move repeated lease fields into an `EnvironmentTemplate`.
2. Keep `EnvironmentLeasePolicy` as the hard-limit layer.
3. Create leases with `templateRef` and only permitted overrides.
4. Confirm `status.resolvedTemplate.configHash` after the lease becomes Active.

## Rollback

Delete templated leases first, then remove templates. Leases without
`templateRef` continue to reconcile on the previous field set. Do not delete
the snapshot field from a live templated lease; cleanup still uses ownership
verification, not the template.
