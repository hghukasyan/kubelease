#!/usr/bin/env bash
# Isolated Kind E2E for EnvironmentTemplate resolution.
# Uses a dedicated cluster and never the caller's current kube context.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

CLUSTER="${KIND_CLUSTER:-kubelease-templates}"
IMG="${IMG:-kubelease:templates}"
CTX="kind-${CLUSTER}"

need() { command -v "$1" >/dev/null || { echo "missing $1"; exit 1; }; }
need kind
need kubectl
need docker

cleanup() {
  kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "==> current context before test: $(kubectl config current-context 2>/dev/null || echo none)"
echo "==> create isolated kind cluster ${CLUSTER}"
kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
kind create cluster --name "$CLUSTER"

echo "==> build and load controller"
docker build -t "$IMG" .
kind load docker-image "$IMG" --name "$CLUSTER"

echo "==> install CRDs + controller on ${CTX}"
kubectl --context "$CTX" apply -k config/crd
make kustomize >/dev/null
(cd config/manager && "$ROOT/bin/kustomize" edit set image "controller=${IMG}")
kubectl --context "$CTX" apply -k config/default
kubectl --context "$CTX" -n kubelease-system set image deployment/kubelease-controller-manager "manager=${IMG}" || true
kubectl --context "$CTX" -n kubelease-system rollout status deploy/kubelease-controller-manager --timeout=180s

echo "==> apply policy + template"
kubectl --context "$CTX" apply -f examples/09-pr-preview-template.yaml

echo "==> wait for templated lease"
kubectl --context "$CTX" wait --for=jsonpath='{.status.phase}'=Active envlease/payment-pr-123 --timeout=120s
HASH="$(kubectl --context "$CTX" get envlease payment-pr-123 -o jsonpath='{.status.resolvedTemplate.configHash}')"
UID_BEFORE="$(kubectl --context "$CTX" get envlease payment-pr-123 -o jsonpath='{.status.resolvedTemplate.templateUID}')"
test -n "$HASH"
test -n "$UID_BEFORE"
NS="$(kubectl --context "$CTX" get envlease payment-pr-123 -o jsonpath='{.status.namespace}')"
kubectl --context "$CTX" get ns "$NS" >/dev/null

echo "==> template update must not change snapshot hash"
kubectl --context "$CTX" patch envtemplate backend-preview --type merge -p '{"spec":{"ttl":"1h"}}'
sleep 3
HASH_AFTER="$(kubectl --context "$CTX" get envlease payment-pr-123 -o jsonpath='{.status.resolvedTemplate.configHash}')"
test "$HASH" = "$HASH_AFTER"

echo "==> CLI validate must not create resources"
make cli >/dev/null
"$ROOT/bin/kubectl-kubelease" template validate -f examples/10-backend-sandbox-template.yaml
if kubectl --context "$CTX" get envtemplate backend-sandbox >/dev/null 2>&1; then
  echo "validate unexpectedly created a template" >&2
  exit 1
fi

echo "==> expire and ownership-verified cleanup"
kubectl --context "$CTX" delete envlease payment-pr-123 --wait=false
for _ in $(seq 1 60); do
  if ! kubectl --context "$CTX" get ns "$NS" >/dev/null 2>&1; then
    echo "TEMPLATE E2E OK"
    exit 0
  fi
  sleep 2
done
echo "timed out waiting for Namespace ${NS} deletion" >&2
exit 1
