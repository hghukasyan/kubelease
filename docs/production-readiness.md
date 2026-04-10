# KubeLease production-readiness audit

Audit date: 2026-04-02 (repository `main` at `cdcf51f`).
Scope: API types, reconcilers, remote client cache, webhook sources, RBAC,
Helm chart, tests, and CI. Production clusters were not accessed.

This document records findings, severity, proposed solutions, and acceptance
criteria. Confirmed critical and high-priority issues are implemented in
follow-up commits on `main`. Existing hardening is listed first so later work
does not duplicate it.

## 1. Inventory

| Area | Current state |
| --- | --- |
| Git | Single long-lived branch `main`; 15 commits from Phase 1 through public-launch docs. No tags. Working tree was clean at audit start. |
| Open PRs | Dependabot only: Ginkgo, controller-runtime 0.25, Gomega, client-go/apimachinery 0.37, Go 1.27 image. No feature PRs. |
| Open issues | None. |
| CRDs | `EnvironmentLease`, `EnvironmentLeasePolicy`, `ClusterTarget` (`platform.kubelease.io/v1alpha1`, cluster-scoped). |
| Controllers | `EnvironmentLeaseReconciler`, `ClusterTargetReconciler`. Leader election supported. |
| Integrations | Generic HTTP webhook and GitHub `pull_request` webhook (`kubelease-webhook`). |
| Packaging | Kustomize (`config/`) and in-repo Helm chart (`charts/kubelease`). Chart does not own CRDs. |
| Tests | Unit tests, envtest controller suites, scaffolded `test/e2e`, Kind smoke (`hack/kind-smoke.sh`), Kind multi-cluster script (`hack/kind-multicluster-e2e.sh`). No fuzz tests. CI does not run `-race`. |
| CI | `ci.yml` (vet, `make test`, lint, govulncheck continue-on-error, manifest diff, Kind smoke on `main` push). `test-e2e.yml` is `workflow_dispatch` only. |

## 2. Already implemented (do not duplicate)

These controls already exist and were treated as baseline:

- Level-based reconcile with finalizer `platform.kubelease.io/finalizer`.
- Status writes skipped when unchanged; finalizer removal retries on conflict.
- Sticky `status.cluster` for **placement selectors after provision**.
- Namespace ownership checks on cleanup: managed-by label, lease label, `kubelease.io/lease-uid`.
- Sticky remote identity (`kube-system` UID) on `ClusterTarget` and lease status.
- Force-cleanup annotation `kubelease.io/force-cleanup-acknowledged=true`.
- Default cleanup mode `RequireRemoteCleanup`; `BestEffort` is explicit.
- Protected names `default`, `kube-system`, `kube-public`, `kube-node-lease`.
- Management labels win over user labels (`MergeLabels`).
- Remote client cache keyed by Secret `resourceVersion` + kubeconfig hash; invalidation on Secret watch / disable / identity drift.
- Per-target outage backoff and concurrency gate.
- Remote `rest.Config` timeout 30s; QPS/burst caps.
- Webhook: constant-time token compare, GitHub HMAC SHA-256, unknown JSON fields rejected, request body limits, name-based and `requestId` idempotency, GitHub delivery annotation for in-lease duplicates.
- Webhook RBAC cannot delete Namespaces or read ClusterTarget kubeconfig Secrets.
- Metrics intentionally omit lease/PR/namespace labels. Cluster-labelled series assume a small ClusterTarget set.
- Conditions and Events for provision, expire, cleanup, policy, and target unavailability.
- Envtest coverage for provision, idempotency, drift, renewal, maxTTL, warnings, expiry, finalizers, policy, idle timeout, touch, crash-after-namespace-create **with a fixed namespace name**, and basic multi-cluster provision.

## 3. Findings

Severity: **Critical** = data loss, cross-tenant wipe, or stuck safety invariant.
**High** = production incident likely under restart, rotation, or concurrency.
**Medium** = hardening / operability gap. **Low** = polish.

### 3.1 Reconciliation correctness

| ID | Severity | Finding |
| --- | --- | --- |
| R1 | **Critical** | `generateName` crash window. After `Create` with `generateName` and before `status.namespace` is persisted, a restart lists no name and creates a **second** Namespace. The existing crash test uses a fixed `spec.namespace.name`, so this path is untested. CLI, webhook, and GitHub leases default to `generateName`. |
| R2 | **Critical** | `spec.clusterRef` is not sticky after provision. `placement.Decide` returns `clusterRef` before the sticky check. Cleanup `resolveTargetSession` also prefers `spec.clusterRef` over `status.cluster`. Changing `clusterRef` after a Namespace exists can provision on cluster B, treat cleanup on B as NotFound, drop the finalizer, and orphan the Namespace on cluster A. |
| R3 | **High** | Expiration vs renewal/touch race. Reconcile reads the lease, then later decides `IsExpired` from that snapshot. A concurrent `touch` or `spec.ttl` extend can lose: idle expiry or TTL cleanup proceeds against stale status. `patchStatusIfChanged` writes the in-memory status onto the latest object and can clobber a newer `status.lastActivityAt`. |
| R4 | **High** | Namespace recreation with a new UID. Status stores only the Namespace **name**. If the managed Namespace is deleted and another Namespace is created with the same name, reconcile may adopt or later delete the replacement when labels/annotations are copied or the object is unmanaged (see S1). |
| R5 | **Medium** | Finalizer add uses `Update` without `RetryOnConflict`. Conflicts requeue via error return; acceptable but noisier than other write paths. |
| R6 | **Medium** | Intermediate `Status().Update` calls that persist `status.cluster` / `status.namespace` do not retry on conflict; they return error and rely on workqueue retry. Correct, but can delay persist and widen R1. |
| R7 | **Low** | `MaxConcurrentReconciles: 4` is per-controller; controller-runtime still serializes the same lease key. Cross-lease placement capacity remains intentionally soft. |

**Idempotency.** Repeated reconcile of an Active lease is idempotent for fixed names. `generateName` is idempotent only after `status.namespace` is stored (R1).

**Controller restart.** Cleanup after Namespace deletion is handled (NotFound → done). Provision restart is safe for fixed names. `generateName` restart is not safe (R1).

**Finalizers.** Present and required before provision. Ownership mismatch stops the hot loop (`Result{}, nil`) and waits for operator action or a watch. Remote unreachable keeps the finalizer under `RequireRemoteCleanup`.

### 3.2 Multi-cluster resilience

| ID | Severity | Finding |
| --- | --- | --- |
| M1 | **High** | `ClusterTarget` deletion counts only `spec.clusterRef`. Placement leases store the target in `status.cluster.name` and typically have empty `clusterRef`. The target finalizer can be removed while those leases still run, after which remote cleanup cannot resolve credentials. |
| M2 | **High** | Several `ClusterTarget` health paths ignore `Status().Update` errors (`_ = r.Status().Update`). Ready/IdentityDrift can fail to persist while metrics still move. |
| M3 | **High** | Remote cleanup skips live identity verification when `status.cluster.remoteIdentity` is empty. A credential swap in that window can address a different cluster that happens to contain the same Namespace name. |
| M4 | **Medium** | Client cache rebuild is mutex-protected and fingerprint-based. Concurrent misses can build two clients; last writer wins. Safe, slightly wasteful. |
| M5 | **Medium** | Remote clients are uncached (direct gets). Good for correctness; list/watch of remote Namespaces is not used, so remote drift depends on `remoteDriftRequeue` (2m) rather than remote watches. Documented tradeoff. |
| M6 | **Low** | Outage tracker and TargetGate already share backoff and per-target concurrency. Keep. |

Remote API outages, credential rotation for the **same** cluster, and Secret `resourceVersion` invalidation are already designed. Gaps are M1–M3.

### 3.3 Security

| ID | Severity | Finding |
| --- | --- | --- |
| S1 | **Critical** | `CanAdoptNamespace` claims **unmanaged** Namespaces with a matching name. Combined with a short protected-name list, a lease with `spec.namespace.name: kubelease-system` (or `ingress-nginx`, `monitoring`, …) can adopt that Namespace, stamp ownership, and delete it on expiry. `docs/security.md` already requires matching lease name **and** UID; the code does not. |
| S2 | **High** | Adoption also succeeds when managed-by/lease labels match but `lease-uid` is missing. Docs require the UID annotation. |
| S3 | **High** | GitHub delivery IDs are stored only on the live lease. After close the lease is deleted, so a replay of the signed `closed` delivery after `reopened` expires the new lease. A replay of `opened` after close recreates the environment. HMAC has no timestamp; in-lease duplicate checks are not sufficient. |
| S4 | **High** | `SecretTokenProvider` caches the webhook/GitHub secret forever. `Invalidate()` is never called. Rotated tokens keep working until process restart; revoked tokens remain accepted. |
| S5 | **High** | Controller ClusterRole can `get/list/watch` **all** Secrets cluster-wide. Required today because `secretRef.namespace` is unconstrained. Stolen controller credentials expose every Secret. |
| S6 | **Medium** | No validating admission webhook. Protected names and policy are enforced at reconcile time; a lease can be created and sit Failed. |
| S7 | **Medium** | Generic webhook trusts caller-supplied `owner`/`team` after shared-token auth. Documented. Token leak is full lease create/expire in the cluster. |
| S8 | **Medium** | User Namespace labels/annotations are copied through. Management keys are overwritten; other keys (including `kubernetes.io/*` on Namespaces) are not filtered. |
| S9 | **Low** | Controller RBAC includes unused `create` on EnvironmentLeases and ClusterTargets. Helm leader-election Leases are ClusterRole-scoped rather than namespaced. |
| S10 | **Low** | Webhook metrics `action` label includes raw GitHub event/action strings (`github:pull_request:opened`). Cardinality stays small in practice but is not a closed enum. |

Cross-tenant policy bypass via webhook JSON is already blocked (`DisallowUnknownFields`; TTL/quota come from policy). ClusterRef mutation (R2) is also a policy/placement bypass after scheduling.

### 3.4 Observability

| ID | Severity | Finding |
| --- | --- | --- |
| O1 | **Medium** | Reconcile errors are wrapped (`get EnvironmentLease`, `add finalizer`) and conditions carry reasons. Some ClusterTarget status write failures are silent (M2). |
| O2 | **Medium** | Ownership mismatch sets `Cleanup=False` / `OwnershipMismatch` and emits no requeue. `kubectl describe` is actionable; a Warning event is not always emitted on that path (status is patched; expire path records CleanupFailed only for non-mismatch errors). |
| O3 | **Low** | `kubelease_cluster_health` and `kubelease_cluster_operations_total` use ClusterTarget name. Safe while operators keep the target set small. Do not add lease labels. |
| O4 | **Low** | No Grafana dashboard (already documented). |

### 3.5 Testing

| ID | Severity | Finding |
| --- | --- | --- |
| T1 | **High** | No race-detector run in Makefile or CI. Status, cache, outage tracker, and token provider are concurrency-sensitive. |
| T2 | **High** | No fuzz tests for webhook JSON decode, GitHub payload parse, or HMAC header parsing. |
| T3 | **High** | Kind e2e workflow is manual; scaffolded `test/e2e` still tests the Kubebuilder manager sample, not EnvironmentLease lifecycle. Kind smoke runs only on `main` push. Multi-cluster Kind script is not in CI. |
| T4 | **Medium** | Envtest does not cover generateName crash recovery, unmanaged adoption refusal, clusterRef mutation, ClusterTarget delete with placement leases, GitHub replay after reopen, or secret rotation. |
| T5 | **Low** | `govulncheck` is `continue-on-error` in CI. |

## 4. Proposed solutions and acceptance criteria

### R1 — Recover generateName Namespaces by ownership labels

**Solution.** Before creating a `generateName` Namespace, list Namespaces with `kubelease.io/lease=<name>` and adopt the one whose `lease-uid` matches. Create only when none exist.

**Acceptance.**

- Envtest: create with `generateName`, clear `status.namespace`, reconcile; still exactly one Namespace; status name restored.
- Restart between Create and status persist cannot allocate a second Namespace for the same lease UID.

### R2 — Sticky cluster after provision

**Solution.** If `status.namespace` is set and `status.cluster.name` is set, placement and cleanup use that name and ignore later `clusterRef` / selector changes. Document as immutable after provision.

**Acceptance.**

- After Active, patching `spec.clusterRef` does not change `status.cluster.name` and cleanup still targets the original cluster.
- Unit test: `Decide` returns sticky status cluster when Namespace exists even if `clusterRef` differs.

### R3 — Re-read lease before expiry; do not clobber newer activity

**Solution.** Immediately before the expiration decision, re-Get the lease. If `resourceVersion`, deletion timestamp, generation, or `lastActivityAt` changed, requeue. On status patch conflict retry, if the latest `lastActivityAt` is newer than the write, abort and requeue instead of overwriting.

**Acceptance.**

- Unit/envtest: touch after the reconcile snapshot cannot be overwritten by a stale status write.
- Extending `spec.ttl` after the snapshot does not delete the Namespace on that stale pass.

### R4 — Record and enforce Namespace UID

**Solution.** Add optional `status.namespaceUID`. Set it when the Namespace is created or adopted. If the live UID differs, refuse adopt/cleanup (`NamespaceUIDMismatch`) and do not delete.

**Acceptance.**

- Recreating a Namespace with the same name and a new UID does not get deleted by the lease.
- Existing leases without `namespaceUID` keep working; the field is filled on the next successful provision reconcile.

### M1 — Count placement leases on ClusterTarget delete

**Solution.** A lease references a target if `spec.clusterRef.name` **or** `status.cluster.name` equals the target.

**Acceptance.** Deleting a ClusterTarget that only placement leases use leaves the target finalizer in place and Ready=False / `TargetHasActiveLeases`.

### M2 — Surface ClusterTarget status write errors

**Solution.** Return `Status().Update` errors to the workqueue.

**Acceptance.** Failed status writes requeue; no ignored update errors on health/delete paths.

### M3 — Require remote identity on remote cleanup

**Solution.** For non-local sessions, probe live identity and compare to `status.cluster.remoteIdentity`. Empty expected identity fails closed (`RemoteCleanupBlocked`) unless force-cleanup is acknowledged.

**Acceptance.** Remote cleanup without recorded identity does not delete. Matching identity still deletes owned Namespaces.

### S1 / S2 — Fail closed on Namespace adoption

**Solution.** Adopt only when managed-by, lease name, **and** lease UID match. Treat `kube-*` prefix plus `kubelease-system` / `kubelease` as protected. Creating a new Namespace with a free name remains allowed.

**Acceptance.**

- Existing unmanaged Namespace with the requested name → `NamespaceAdoptRefused`, Namespace unchanged.
- Managed Namespace with matching labels but wrong/missing UID → refuse.
- Crash recovery of a Namespace this lease already owns still succeeds.

### S3 — Durable GitHub delivery ledger

**Solution.** After HMAC verification, record `X-GitHub-Delivery` in a namespaced ConfigMap before/after successful handling. Reject missing delivery IDs. Duplicates return 200 without mutating leases, including after the lease object is gone.

**Acceptance.**

- Replay of the same delivery is a no-op.
- Sequence open → close → reopen → replay close leaves the reopened lease intact.
- Replay of open after close does not recreate the lease.
- Webhook Role can manage only that ConfigMap in its namespace.

### S4 — Reload webhook secrets

**Solution.** `SecretTokenProvider.Token` re-reads the Secret (compare `resourceVersion` or always Get with the uncached webhook client).

**Acceptance.** Unit test: update Secret data; next `Token()` returns the new value without process restart.

### T1 / T2 — Race detector and fuzz seeds

**Solution.** Add `make test-race` and CI `-race` for packages that do not need envtest binaries where practical; run envtest with `-race` in CI if time allows. Add fuzz tests with seed corpora for `decodeRequest`, GitHub payload parse, and `VerifyGitHubSignature`. `go test` executes the seeds.

**Acceptance.** `go test -race` on unit packages is green. Fuzz targets compile and seed corpora pass.

### T3 — Kind failure scenarios

**Solution.** Keep Kind usage isolated (create/delete dedicated clusters). Extend smoke or a dedicated script for generateName restart and unmanaged adoption when Docker is available. Do not point tests at production kubeconfigs.

**Acceptance.** Documented Kind commands; results recorded. If Docker is unavailable, that is a blocker, not a silent skip of the requirement.

## 5. Out of scope for this pass (remain open)

- S5 Secret RBAC narrowing (needs a documented, possibly breaking, secret-namespace constraint).
- S6 validating admission webhook.
- S8 Namespace label allow-list.
- Grafana dashboards and outbound notifications.
- Publishing images, Helm OCI, or tags.
- Merging Dependabot PRs.

## 6. Implementation status

The following confirmed critical and high findings were fixed on `main` without rewriting history:

| ID | Status |
| --- | --- |
| R1 generateName crash recovery | Fixed: list owned Namespaces before Create |
| R2 sticky cluster / clusterRef mutation | Fixed: Decide and cleanup prefer `status.cluster` after provision |
| R3 expire vs renew/touch race | Fixed: refresh before expiry; refuse stale `lastActivityAt` overwrite |
| R4 Namespace recreation UID | Fixed: optional `status.namespaceUID` enforced on adopt/cleanup |
| M1 ClusterTarget delete vs placement leases | Fixed: count `spec.clusterRef` and `status.cluster.name` |
| M2 ignored ClusterTarget status writes | Fixed: return update errors |
| M3 remote cleanup without identity | Fixed: fail closed when identity is missing |
| S1/S2 unmanaged / missing-UID adoption | Fixed: adopt only owned Namespaces; protect `kube-*` and operator namespaces |
| S3 GitHub delivery replay | Fixed: durable ConfigMap ledger + required delivery ID |
| S4 webhook secret cache | Fixed: re-read Secret on every Token() |
| T1 race detector | Added `make test-race` and a CI step |
| T2 fuzz seeds | Added fuzz targets for webhook decode, GitHub payload, HMAC header |

Backward compatible API addition: `EnvironmentLease.status.namespaceUID` is optional. Existing leases without the field continue to reconcile; the UID is recorded on the next successful provision pass. Adoption is stricter than before: a pre-created unlabeled Namespace with the requested name is refused instead of claimed.

## 7. Verification results (this audit)

| Command | Result |
| --- | --- |
| `make test` | Pass (unit + envtest; controller suite 23 specs including new cases) |
| `make test-unit` | Pass |
| `make test-race` | Pass |
| `make test-integration` | Pass |
| `make lint` | Pass (0 issues) |
| Kind smoke / multi-cluster e2e | **Not run**: Docker daemon unavailable on the audit host |

Kind remains a blocker for live failure-injection (remote API down, credential rotation against a second cluster). Envtest covers ownership, generateName recovery, UID mismatch, and multi-cluster provision against the same API server.

## 8. Residual risks after fixes

- Cluster-wide Secret read on the controller (S5).
- No admission webhook (S6). Users can still create leases that later fail closed.
- `BestEffort` cleanup and force-cleanup can still orphan remote Namespaces by design.
- Soft `maxActiveLeases` races.
- Remote drift is poll-based (2m), not watch-based.
- Permanent loss of a target cluster still requires operator acknowledgement to drop the lease finalizer.
- GitHub ledger ConfigMap grows until TTL prune (7d / 4000 keys).
- Kind e2e was not executed here because Docker was not running.
- Strict adoption refuses previously allowed unlabeled Namespaces; operators who pre-created unlabeled Namespaces must label them with lease name + UID or use `generateName`.

## 9. How to re-verify

```bash
make test
make test-race
make lint
# Kind (isolated; requires Docker):
#   kind create cluster --name kubelease-smoke && make test-smoke
#   ./hack/kind-multicluster-e2e.sh
```
