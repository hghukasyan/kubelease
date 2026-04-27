#!/usr/bin/env bash
# Isolated Kind E2E for capacity-aware placement.
# Uses dedicated clusters and never the caller's current kube context or any
# production cluster. Two clusters keep the test runnable on a laptop that
# already has another Kind cluster.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

CONTROL="${KIND_CONTROL:-kubelease-cap-control}"
EAST="${KIND_EAST:-kubelease-cap-east}"
IMG="${IMG:-kubelease:capacity}"
CTX_CONTROL="kind-${CONTROL}"
CTX_EAST="kind-${EAST}"

need() { command -v "$1" >/dev/null || { echo "missing $1"; exit 1; }; }
need kind
need kubectl
need docker

cleanup() {
  kind delete cluster --name "$CONTROL" >/dev/null 2>&1 || true
  kind delete cluster --name "$EAST" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "==> current context before test: $(kubectl config current-context 2>/dev/null || echo none)"
echo "==> create isolated kind clusters"
kind delete cluster --name "$CONTROL" >/dev/null 2>&1 || true
kind delete cluster --name "$EAST" >/dev/null 2>&1 || true
kind create cluster --name "$CONTROL"
kind create cluster --name "$EAST"

echo "==> build and load controller"
docker build -t "$IMG" .
kind load docker-image "$IMG" --name "$CONTROL"

echo "==> install CRDs + controller on ${CTX_CONTROL}"
kubectl --context "$CTX_CONTROL" apply -k config/crd
make kustomize >/dev/null
(cd config/manager && "$ROOT/bin/kustomize" edit set image "controller=${IMG}")
kubectl --context "$CTX_CONTROL" apply -k config/default
kubectl --context "$CTX_CONTROL" -n kubelease-system set image deployment/kubelease-controller-manager "manager=${IMG}" || true
kubectl --context "$CTX_CONTROL" -n kubelease-system rollout status deploy/kubelease-controller-manager --timeout=180s

NS_CREDS=kubelease-system
kind get kubeconfig --name "$EAST" --internal > /tmp/east.kubeconfig
kubectl --context "$CTX_CONTROL" -n "$NS_CREDS" create secret generic east-kubeconfig \
  --from-file=kubeconfig=/tmp/east.kubeconfig \
  --dry-run=client -o yaml | kubectl --context "$CTX_CONTROL" apply -f -

cat <<EOF | kubectl --context "$CTX_CONTROL" apply -f -
apiVersion: platform.kubelease.io/v1alpha1
kind: ClusterTarget
metadata:
  name: east
  labels:
    kubelease.io/region: us-east
    kubelease.io/tier: dev
spec:
  credentials:
    secretRef:
      name: east-kubeconfig
      namespace: ${NS_CREDS}
  maxActiveLeases: 1
  placementWeight: 100
EOF

echo "==> wait for ClusterTarget Ready + capacity telemetry"
for _ in $(seq 1 60); do
  ready="$(kubectl --context "$CTX_CONTROL" get clustertarget east -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null || true)"
  observed="$(kubectl --context "$CTX_CONTROL" get clustertarget east -o jsonpath='{.status.capacity.observedAt}' 2>/dev/null || true)"
  if [[ "$ready" == "True" && -n "$observed" ]]; then
    break
  fi
  sleep 2
done
if ! kubectl --context "$CTX_CONTROL" get clustertarget east -o jsonpath='{.status.capacity.allocatableCPU}' | grep -q .; then
  echo "ClusterTarget east did not publish allocatable CPU" >&2
  kubectl --context "$CTX_CONTROL" get clustertarget east -o yaml || true
  kubectl --context "$CTX_CONTROL" -n kubelease-system logs deploy/kubelease-controller-manager --tail=80 || true
  exit 1
fi

echo "==> concurrent placement against maxActiveLeases=1"
cat <<EOF | kubectl --context "$CTX_CONTROL" apply -f -
apiVersion: platform.kubelease.io/v1alpha1
kind: EnvironmentLease
metadata:
  name: cap-one
spec:
  ttl: 30m
  placement:
    selector:
      matchLabels:
        kubelease.io/tier: dev
    strategy: LeastAllocated
  namespace:
    generateName: cap-one-
---
apiVersion: platform.kubelease.io/v1alpha1
kind: EnvironmentLease
metadata:
  name: cap-two
spec:
  ttl: 30m
  placement:
    selector:
      matchLabels:
        kubelease.io/tier: dev
    strategy: LeastAllocated
  namespace:
    generateName: cap-two-
EOF

active=0
pending=0
for _ in $(seq 1 60); do
  active=0
  pending=0
  for name in cap-one cap-two; do
    phase="$(kubectl --context "$CTX_CONTROL" get envlease "$name" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
    ns="$(kubectl --context "$CTX_CONTROL" get envlease "$name" -o jsonpath='{.status.namespace}' 2>/dev/null || true)"
    if [[ -n "$ns" ]]; then
      active=$((active + 1))
    fi
    if [[ "$phase" == "Pending" ]]; then
      pending=$((pending + 1))
    fi
  done
  if [[ "$active" -eq 1 && "$pending" -eq 1 ]]; then
    break
  fi
  sleep 2
done
if [[ "$active" -ne 1 || "$pending" -ne 1 ]]; then
  echo "expected 1 active and 1 pending, got active=${active} pending=${pending}" >&2
  kubectl --context "$CTX_CONTROL" get envlease -o yaml || true
  kubectl --context "$CTX_CONTROL" get clustercapacityledger -o yaml || true
  kubectl --context "$CTX_CONTROL" get clustertarget east -o yaml || true
  exit 1
fi

winner=cap-one
if [[ -z "$(kubectl --context "$CTX_CONTROL" get envlease cap-one -o jsonpath='{.status.namespace}')" ]]; then
  winner=cap-two
fi

echo "==> CLI capacity and placement explain"
make cli >/dev/null
kind get kubeconfig --name "$CONTROL" > /tmp/kubelease-cap-control.kubeconfig
export KUBECONFIG=/tmp/kubelease-cap-control.kubeconfig
"$ROOT/bin/kubectl-kubelease" cluster capacity | tee /tmp/kubelease-capacity.txt
grep -q east /tmp/kubelease-capacity.txt
"$ROOT/bin/kubectl-kubelease" placement explain "$winner" | tee /tmp/kubelease-explain.txt
grep -q Selected /tmp/kubelease-explain.txt
grep -q Reason /tmp/kubelease-explain.txt
grep -q east /tmp/kubelease-explain.txt
if grep -q "environment budget exhausted" /tmp/kubelease-explain.txt; then
  echo "explain treated the lease's own reservation as exhaustion" >&2
  exit 1
fi

echo "==> sticky placement must not migrate"
cluster="$(kubectl --context "$CTX_CONTROL" get envlease "$winner" -o jsonpath='{.status.cluster.name}')"
kubectl --context "$CTX_CONTROL" patch clustertarget "$cluster" --type merge -p '{"spec":{"enabled":false}}'
sleep 5
cluster_after="$(kubectl --context "$CTX_CONTROL" get envlease "$winner" -o jsonpath='{.status.cluster.name}')"
test "$cluster" = "$cluster_after"

echo "CAPACITY E2E OK"
