#!/usr/bin/env bash
# Kind demo: suspend, controller restart, resume, and TTL expiration.
# Creates a dedicated Kind cluster unless KIND_CLUSTER is already running.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

CLUSTER="${KIND_CLUSTER:-kubelease-hibernate}"
IMG="${IMG:-kubelease:hibernate}"
LEASE_NAME="${LEASE_NAME:-hibernate-demo}"
NS_NAME="preview-${LEASE_NAME}"

need() {
  command -v "$1" >/dev/null 2>&1 || {
    echo "error: required command not found: $1" >&2
    exit 1
  }
}

need kind
need docker
need kubectl
need go

echo "==> KubeLease hibernation demo"
echo "    Kind cluster: ${CLUSTER}"

if kind get clusters 2>/dev/null | grep -qx "${CLUSTER}"; then
  echo "==> Reusing Kind cluster ${CLUSTER}"
else
  echo "==> Creating Kind cluster ${CLUSTER}"
  kind create cluster --name "${CLUSTER}"
fi

kubectl config use-context "kind-${CLUSTER}" >/dev/null

echo "==> Building and loading controller image"
docker build -t "${IMG}" .
kind load docker-image "${IMG}" --name "${CLUSTER}"

echo "==> Installing CRDs and controller"
make install
make kustomize >/dev/null
(
  cd config/manager
  "${ROOT}/bin/kustomize" edit set image "controller=${IMG}"
)
"${ROOT}/bin/kustomize" build config/default | kubectl apply -f -
kubectl -n kubelease-system rollout status deploy/kubelease-controller-manager --timeout=180s

echo "==> Building CLI"
make cli
export PATH="${ROOT}/bin:${PATH}"

if kubectl get envlease "${LEASE_NAME}" >/dev/null 2>&1; then
  kubectl kubelease expire "${LEASE_NAME}" || true
  kubectl wait --for=delete "environmentlease/${LEASE_NAME}" --timeout=120s || true
fi

echo "==> Creating EnvironmentLease with a short maxTTL so expiration is observable"
cat <<EOF | kubectl apply -f -
apiVersion: platform.kubelease.io/v1alpha1
kind: EnvironmentLease
metadata:
  name: ${LEASE_NAME}
spec:
  ttl: 3m
  maxTTL: 3m
  renewable: false
  namespace:
    name: ${NS_NAME}
  suspension:
    idleAfter: 2m
    resumeStrategy: Manual
    desiredState: Active
EOF

echo "==> Waiting for Active"
for i in $(seq 1 60); do
  phase="$(kubectl get envlease "${LEASE_NAME}" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  if [[ "${phase}" == "Active" ]]; then
    break
  fi
  sleep 2
done
kubectl get envlease "${LEASE_NAME}"

echo "==> Deploying opted-in workload plus durable Secret/PVC"
kubectl -n "${NS_NAME}" apply -f - <<'EOF'
apiVersion: v1
kind: Secret
metadata:
  name: app-secret
stringData:
  token: keep-me
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: app-data
spec:
  accessModes: ["ReadWriteOnce"]
  resources:
    requests:
      storage: 64Mi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  annotations:
    kubelease.io/suspend: "true"
  labels:
    app: web
spec:
  replicas: 2
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
        - name: web
          image: nginx:1.27
          resources:
            requests:
              cpu: 50m
              memory: 32Mi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: sidecar
  labels:
    app: sidecar
spec:
  replicas: 1
  selector:
    matchLabels:
      app: sidecar
  template:
    metadata:
      labels:
        app: sidecar
    spec:
      containers:
        - name: sidecar
          image: nginx:1.27
          resources:
            requests:
              cpu: 10m
              memory: 16Mi
EOF

kubectl -n "${NS_NAME}" rollout status deploy/web --timeout=180s

echo "==> Suspending"
kubectl kubelease suspend "${LEASE_NAME}" --wait --timeout 2m
kubectl -n "${NS_NAME}" get deploy
web_replicas="$(kubectl -n "${NS_NAME}" get deploy web -o jsonpath='{.spec.replicas}')"
side_replicas="$(kubectl -n "${NS_NAME}" get deploy sidecar -o jsonpath='{.spec.replicas}')"
if [[ "${web_replicas}" != "0" ]]; then
  echo "error: opted-in Deployment was not scaled to 0" >&2
  exit 1
fi
if [[ "${side_replicas}" != "1" ]]; then
  echo "error: unannotated Deployment was modified" >&2
  exit 1
fi
kubectl -n "${NS_NAME}" get secret app-secret
kubectl -n "${NS_NAME}" get pvc app-data

echo "==> Restarting controller while Suspended"
kubectl -n kubelease-system rollout restart deploy/kubelease-controller-manager
kubectl -n kubelease-system rollout status deploy/kubelease-controller-manager --timeout=180s
phase="$(kubectl get envlease "${LEASE_NAME}" -o jsonpath='{.status.phase}')"
if [[ "${phase}" != "Suspended" ]]; then
  echo "error: expected Suspended after controller restart, got ${phase}" >&2
  kubectl get envlease "${LEASE_NAME}" -o yaml
  exit 1
fi
snap="$(kubectl get envlease "${LEASE_NAME}" -o jsonpath='{.status.suspension.workloads[0].replicas}')"
if [[ "${snap}" != "2" ]]; then
  echo "error: replica snapshot lost after restart (got ${snap})" >&2
  exit 1
fi

echo "==> Resuming"
kubectl kubelease resume "${LEASE_NAME}" --wait --timeout 2m
kubectl -n "${NS_NAME}" rollout status deploy/web --timeout=180s
web_replicas="$(kubectl -n "${NS_NAME}" get deploy web -o jsonpath='{.spec.replicas}')"
if [[ "${web_replicas}" != "2" ]]; then
  echo "error: resume did not restore replicas (got ${web_replicas})" >&2
  exit 1
fi

echo "==> Waiting for maxTTL expiration (hibernation must not bypass policy)"
kubectl wait --for=delete "environmentlease/${LEASE_NAME}" --timeout=5m
if kubectl get ns "${NS_NAME}" >/dev/null 2>&1; then
  echo "error: namespace still present after expiration" >&2
  exit 1
fi

echo
echo "Hibernation demo complete: suspend, restart, resume, and expiration all succeeded."
echo "Released request estimates are visible on the lease status during Suspended;"
echo "they are Kubernetes request estimates, not financial savings."
