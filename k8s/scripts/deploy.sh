#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
K8S_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${K8S_DIR}/.." && pwd)"
SECRET_ENV="${K8S_DIR}/secret.env"

if [[ ! -f "${SECRET_ENV}" ]]; then
  echo "Missing ${SECRET_ENV}." >&2
  echo "Copy ${K8S_DIR}/secret.env.example to ${SECRET_ENV} and fill in the values." >&2
  exit 1
fi

if ! minikube status >/dev/null 2>&1; then
  minikube start
fi

minikube addons enable ingress >/dev/null

if kubectl -n ingress-nginx get deployment ingress-nginx-controller >/dev/null 2>&1; then
  kubectl -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=180s
  kubectl -n ingress-nginx wait --for=condition=Ready pod -l app.kubernetes.io/component=controller --timeout=180s
fi

minikube image build --all -t area-backend:local "${REPO_ROOT}/backend"
minikube image build --all -t area-frontend:local "${REPO_ROOT}/frontend"

kubectl apply -f "${K8S_DIR}/namespace.yaml"

EXISTING_DEPLOYMENTS=false
if kubectl -n area get deployment backend >/dev/null 2>&1; then
  EXISTING_DEPLOYMENTS=true
fi

for attempt in 1 2 3 4 5; do
  if kubectl apply -k "${K8S_DIR}"; then
    break
  fi
  if [[ "${attempt}" -eq 5 ]]; then
    echo "Failed to apply Kubernetes manifests." >&2
    exit 1
  fi
  sleep 3
done

if [[ "${EXISTING_DEPLOYMENTS}" == "true" ]]; then
  kubectl -n area rollout restart deployment/backend deployment/frontend
fi
kubectl -n area rollout status statefulset/postgres --timeout=180s
kubectl -n area rollout status deployment/backend --timeout=180s
kubectl -n area rollout status deployment/frontend --timeout=180s

MINIKUBE_IP="$(minikube ip)"
echo
echo "Deployment is ready."
echo "Make sure both hostnames resolve to the minikube IP:"
echo "  echo '${MINIKUBE_IP} area.local api.area.local' | sudo tee -a /etc/hosts"
echo
echo "Web client: http://area.local"
echo "API:        http://api.area.local"
echo "Health:     http://api.area.local/health"
