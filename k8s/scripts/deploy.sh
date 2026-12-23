#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
K8S_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${K8S_DIR}/.." && pwd)"
SECRET_ENV="${K8S_DIR}/secret.env"
FRONTEND_CONFIG_SOURCE="${K8S_DIR}/frontend-config-configmap.yaml"

NAMESPACE="area"
HISTORY_CONFIGMAP="area-deploy-history"
BACKEND_IMAGE="ghcr.io/hugoschool/area-backend"
FRONTEND_IMAGE="ghcr.io/hugoschool/area-frontend"

SNAPSHOT_CONFIG_RESOURCES=(configmap/area-config configmap/frontend-config)
SNAPSHOT_SECRET_RESOURCES=(secret/area-secrets)
SNAPSHOT_CLUSTER_RESOURCES=(
  service/backend
  service/frontend
  service/postgres
  ingress/area
  poddisruptionbudget/backend
  poddisruptionbudget/frontend
)
SNAPSHOT_WORKLOAD_RESOURCES=(
  deployment/backend
  deployment/frontend
  statefulset/postgres
)

ROLLOUT_TIMEOUT="${ROLLOUT_TIMEOUT:-180s}"
CHECK_TIMEOUT="${CHECK_TIMEOUT:-60}"
CHECK_INTERVAL="${CHECK_INTERVAL:-2}"

MODE="release"
TAG=""
TARGET_VERSION=""
TARGET_COMMIT=""
LOCAL_DIRTY="false"
LOCAL_BACKEND_IMAGE=""
LOCAL_FRONTEND_IMAGE=""
RENDER_DIR=""
RENDER_OVERLAY_DIR=""
SNAPSHOT_DIR=""
SNAPSHOT_AVAILABLE="false"
PREVIOUS_VERSION=""
PREVIOUS_COMMIT=""

cleanup_render_dir() {
  if [[ -n "${RENDER_DIR:-}" && -d "${RENDER_DIR}" ]]; then
    rm -rf "${RENDER_DIR}" || true
  fi
  RENDER_DIR=""
  RENDER_OVERLAY_DIR=""
}

cleanup() {
  cleanup_render_dir
  if [[ -n "${SNAPSHOT_DIR}" && -d "${SNAPSHOT_DIR}" ]]; then
    rm -rf "${SNAPSHOT_DIR}"
  fi
}

usage() {
  cat <<'EOF'
Usage: ./k8s/scripts/deploy.sh [RELEASE_TAG]
       ./k8s/scripts/deploy.sh --local

Deploys the backend and frontend to the local Kubernetes cluster.

RELEASE_TAG deploys the published ghcr.io images for that version tag
(for example v1.2.3). When omitted, the latest GitHub release tag is used.
Release deployments pull published images and never build images.

--local builds backend and frontend images from the current working tree on
every minikube node, verifies them on every node, and deploys them with version
local-<short-sha>[-dirty] and unique local image tags. Local mode is for
development and does not publish or deploy a release.

After rollout, the script checks /version, /ping, /catalog, frontend /config.js
and the web client entry point. On failure it restores the previous live
cluster resources snapshot and records the result in the
area-deploy-history ConfigMap.

Environment:
  ROLLOUT_TIMEOUT  kubectl rollout timeout, e.g. 180s, 3m (default: 180s)
  CHECK_TIMEOUT    post-deploy check timeout in seconds (default: 60)
  CHECK_INTERVAL   seconds between check attempts (default: 2)
  EXPECTED_COMMIT  override the commit resolved for RELEASE_TAG
EOF
}

resolve_commit() {
  local ref="$1"
  local commit=""

  if commit="$(git -C "${REPO_ROOT}" rev-parse --verify --quiet "${ref}^{commit}" 2>/dev/null)"; then
    printf '%s\n' "${commit}"
    return 0
  fi
  if commit="$(git -C "${REPO_ROOT}" ls-remote --exit-code origin "refs/tags/${ref}^{}" 2>/dev/null | awk 'NR == 1 { print $1 }')" && [[ -n "${commit}" ]]; then
    printf '%s\n' "${commit}"
    return 0
  fi
  if commit="$(git -C "${REPO_ROOT}" ls-remote --exit-code origin "refs/tags/${ref}" 2>/dev/null | awk 'NR == 1 { print $1 }')" && [[ -n "${commit}" ]]; then
    printf '%s\n' "${commit}"
    return 0
  fi
  return 1
}

deployment_annotation() {
  local deployment="$1"
  local key="$2"
  local value=""

  value="$(kubectl -n "${NAMESPACE}" get deployment "${deployment}" \
    -o go-template="{{with .spec.template.metadata.annotations}}{{index . \"area.hugoschool.dev/${key}\"}}{{end}}" \
    2>/dev/null || true)"
  value="${value%$'\n'}"
  if [[ "${value}" == "<no value>" || "${value}" == "dev" ]]; then
    value=""
  fi
  printf '%s' "${value}"
}

deployment_replicas() {
  local deployment="$1"
  local replicas=""

  replicas="$(kubectl -n "${NAMESPACE}" get deployment "${deployment}" \
    -o jsonpath='{.spec.replicas}' 2>/dev/null || true)"
  replicas="${replicas%$'\n'}"
  printf '%s' "${replicas}"
}

verify_image_on_all_nodes() {
  local image="$1"
  local nodes=""
  local node=""

  nodes="$(minikube node list 2>/dev/null | awk 'NF >= 1 { print $1 }' || true)"
  if [[ -z "${nodes}" ]]; then
    echo "Could not list minikube nodes to verify ${image}." >&2
    return 1
  fi
  while IFS= read -r node; do
    [[ -z "${node}" ]] && continue
    if ! minikube ssh -n "${node}" -- docker image inspect "${image}" >/dev/null 2>&1 &&
      ! minikube ssh -n "${node}" -- sudo crictl inspecti "${image}" >/dev/null 2>&1; then
      echo "Image ${image} is missing on minikube node ${node}." >&2
      return 1
    fi
  done <<< "${nodes}"
  return 0
}

record_history() {
  local outcome="$1"
  local from="${2:-none}"
  local to="${3:-none}"
  local detail="${4:-}"
  local timestamp
  local entry
  local existing=""
  local updated=""

  timestamp="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  entry="${timestamp} ${outcome} from=${from:-none} to=${to:-none}${detail:+ ${detail}}"
  printf '%s\n' "${entry}"

  existing="$(kubectl -n "${NAMESPACE}" get configmap "${HISTORY_CONFIGMAP}" \
    -o go-template='{{with .data}}{{index . "history"}}{{end}}' 2>/dev/null || true)"
  existing="${existing%$'\n'}"
  if [[ "${existing}" == "<no value>" ]]; then
    existing=""
  fi
  if [[ -n "${existing}" ]]; then
    updated="${existing}"$'\n'"${entry}"
  else
    updated="${entry}"
  fi
  updated="$(printf '%s\n' "${updated}" | tail -n 50)"
  kubectl -n "${NAMESPACE}" create configmap "${HISTORY_CONFIGMAP}" \
    --from-literal="history=${updated}" \
    --dry-run=client -o yaml 2>/dev/null | kubectl apply -f - >/dev/null 2>&1 || \
    echo "warning: could not update deployment history ConfigMap '${HISTORY_CONFIGMAP}'" >&2
}

JQ_CLEAN_LIST='
def clean:
  del(
    .metadata.resourceVersion,
    .metadata.uid,
    .metadata.creationTimestamp,
    .metadata.generation,
    .metadata.managedFields,
    .metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"],
    .status
  );
{apiVersion: "v1", kind: "List", items: [.items[] | clean]}
'

JQ_CLEAN_SINGLE='
def clean:
  del(
    .metadata.resourceVersion,
    .metadata.uid,
    .metadata.creationTimestamp,
    .metadata.generation,
    .metadata.managedFields,
    .metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"],
    .status
  );
{apiVersion: "v1", kind: "List", items: [. | clean]}
'

snapshot_previous_deployment() {
  local dir="$1"

  if ! kubectl -n "${NAMESPACE}" get "${SNAPSHOT_CONFIG_RESOURCES[@]}" -o json \
    2>/dev/null | jq "${JQ_CLEAN_LIST}" > "${dir}/config.json"; then
    return 1
  fi
  if ! kubectl -n "${NAMESPACE}" get "${SNAPSHOT_SECRET_RESOURCES[@]}" -o json \
    2>/dev/null | jq "${JQ_CLEAN_SINGLE}" > "${dir}/secret.json"; then
    return 1
  fi
  if ! kubectl -n "${NAMESPACE}" get "${SNAPSHOT_CLUSTER_RESOURCES[@]}" -o json \
    2>/dev/null | jq "${JQ_CLEAN_LIST}" > "${dir}/cluster.json"; then
    return 1
  fi
  if ! kubectl -n "${NAMESPACE}" get "${SNAPSHOT_WORKLOAD_RESOURCES[@]}" -o json \
    2>/dev/null | jq "${JQ_CLEAN_LIST}" > "${dir}/workloads.json"; then
    return 1
  fi
  chmod 600 "${dir}/config.json" "${dir}/secret.json" \
    "${dir}/cluster.json" "${dir}/workloads.json"
  return 0
}

restore_snapshot() {
  local dir="$1"

  kubectl apply -f "${dir}/config.json" >/dev/null || return 1
  kubectl apply -f "${dir}/secret.json" >/dev/null || return 1
  kubectl apply -f "${dir}/cluster.json" >/dev/null || return 1
  kubectl apply -f "${dir}/workloads.json" >/dev/null || return 1
  kubectl -n "${NAMESPACE}" rollout status statefulset/postgres --timeout="${ROLLOUT_TIMEOUT}" || return 1
  kubectl -n "${NAMESPACE}" rollout status deployment/backend --timeout="${ROLLOUT_TIMEOUT}" || return 1
  kubectl -n "${NAMESPACE}" rollout status deployment/frontend --timeout="${ROLLOUT_TIMEOUT}" || return 1
}

render_frontend_config_js() {
  local version="$1"
  local commit="$2"
  local js=""

  js="$(awk -v version="${version}" -v commit="${commit}" '
    /^  config\.js: \|$/ { in_config = 1; next }
    in_config {
      if ($0 !~ /^    /) { exit }
      if ($0 ~ /^[[:space:]]*version: "dev",$/) {
        match($0, /^[[:space:]]*/)
        print substr($0, 1, RLENGTH) "version: \"" version "\","
      } else if ($0 ~ /^[[:space:]]*commit: "dev",$/) {
        match($0, /^[[:space:]]*/)
        print substr($0, 1, RLENGTH) "commit: \"" commit "\","
      } else {
        print
      }
    }
  ' "${FRONTEND_CONFIG_SOURCE}")"
  if [[ -z "${js}" || "${js}" != *"window.__AREA_CONFIG__"* ]]; then
    echo "Could not read frontend config.js from ${FRONTEND_CONFIG_SOURCE}." >&2
    return 1
  fi
  if [[ "${js}" != *"version: \"${version}\""* || "${js}" != *"commit: \"${commit}\""* ]]; then
    echo "Could not render version/commit into frontend config.js." >&2
    return 1
  fi
  printf '%s\n' "${js}"
}

prepare_render_dir() {
  local version="$1"
  local commit="$2"
  local backend_image="$3"
  local frontend_image="$4"
  local pull_policy="$5"
  local deployed_at=""
  local base_rel=""
  local frontend_js=""

  cleanup_render_dir
  if ! RENDER_DIR="$(mktemp -d "${TMPDIR:-/tmp}/area-render.XXXXXX")"; then
    RENDER_DIR=""
    return 1
  fi
  if ! chmod 700 "${RENDER_DIR}" ||
    ! mkdir -p "${RENDER_DIR}/overlay"; then
    cleanup_render_dir
    return 1
  fi
  RENDER_OVERLAY_DIR="${RENDER_DIR}/overlay"
  deployed_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  if ! base_rel="$(realpath --relative-to="${RENDER_OVERLAY_DIR}" "${K8S_DIR}")"; then
    cleanup_render_dir
    return 1
  fi
  if ! frontend_js="$(render_frontend_config_js "${version}" "${commit}")"; then
    cleanup_render_dir
    return 1
  fi

  cat > "${RENDER_OVERLAY_DIR}/kustomization.yaml" <<EOF
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ${base_rel}
patches:
  - path: area-config-patch.yaml
  - path: frontend-config-patch.yaml
  - path: backend-patch.yaml
  - path: frontend-patch.yaml
EOF
  cat > "${RENDER_OVERLAY_DIR}/area-config-patch.yaml" <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: area-config
  namespace: ${NAMESPACE}
data:
  APP_VERSION: "${version}"
EOF
  cat > "${RENDER_OVERLAY_DIR}/frontend-config-patch.yaml" <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: frontend-config
  namespace: ${NAMESPACE}
data:
  config.js: |
${frontend_js}
EOF
  cat > "${RENDER_OVERLAY_DIR}/backend-patch.yaml" <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: backend
  namespace: ${NAMESPACE}
spec:
  template:
    metadata:
      annotations:
        area.hugoschool.dev/release: "${version}"
        area.hugoschool.dev/commit: "${commit}"
        area.hugoschool.dev/deployed-at: "${deployed_at}"
    spec:
      containers:
        - name: backend
          image: "${backend_image}"
          imagePullPolicy: ${pull_policy}
EOF
  cat > "${RENDER_OVERLAY_DIR}/frontend-patch.yaml" <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: frontend
  namespace: ${NAMESPACE}
spec:
  template:
    metadata:
      annotations:
        area.hugoschool.dev/release: "${version}"
        area.hugoschool.dev/commit: "${commit}"
        area.hugoschool.dev/deployed-at: "${deployed_at}"
    spec:
      containers:
        - name: frontend
          image: "${frontend_image}"
          imagePullPolicy: ${pull_policy}
EOF
  return 0
}

apply_manifests() {
  local version="$1"
  local commit="$2"
  local backend_image="$3"
  local frontend_image="$4"
  local pull_policy="$5"

  if ! prepare_render_dir "${version}" "${commit}" "${backend_image}" "${frontend_image}" "${pull_policy}"; then
    return 1
  fi
  if ! kubectl kustomize --load-restrictor=LoadRestrictionsNone "${RENDER_OVERLAY_DIR}" \
    | kubectl apply -f - >/dev/null; then
    cleanup_render_dir
    return 1
  fi
  cleanup_render_dir
  kubectl -n "${NAMESPACE}" rollout status statefulset/postgres --timeout="${ROLLOUT_TIMEOUT}" || return 1
  kubectl -n "${NAMESPACE}" rollout status deployment/backend --timeout="${ROLLOUT_TIMEOUT}" || return 1
  kubectl -n "${NAMESPACE}" rollout status deployment/frontend --timeout="${ROLLOUT_TIMEOUT}" || return 1
}

apply_release() {
  local tag="$1"
  local commit="$2"

  apply_manifests "${tag}" "${commit}" "${BACKEND_IMAGE}:${tag}" "${FRONTEND_IMAGE}:${tag}" "IfNotPresent"
}

apply_local() {
  local version="$1"
  local commit="$2"

  apply_manifests "${version}" "${commit}" "${LOCAL_BACKEND_IMAGE}" "${LOCAL_FRONTEND_IMAGE}" "Never"
}

extract_json_string() {
  local body="$1"
  local key="$2"

  printf '%s' "${body}" | sed -n "s/.*\"${key}\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p"
}

check_running_product() {
  local version="$1"
  local commit="$2"
  local ip="$3"
  local deadline=$((SECONDS + CHECK_TIMEOUT))
  local last_error=""
  local version_body=""
  local reported_version=""
  local reported_commit=""
  local ping_body=""
  local config_body=""

  while (( SECONDS < deadline )); do
    if ! version_body="$(curl -fsS --max-time 3 --resolve "api.area.local:80:${ip}" "http://api.area.local/version" 2>/dev/null)"; then
      last_error="GET http://api.area.local/version failed"
    else
      reported_version="$(extract_json_string "${version_body}" version)"
      reported_commit="$(extract_json_string "${version_body}" commit)"
      if [[ "${reported_version}" != "${version}" || "${reported_commit}" != "${commit}" ]]; then
        last_error="reported version=${reported_version:-<empty>} commit=${reported_commit:-<empty>}, expected ${version} ${commit}"
      elif ! ping_body="$(curl -fsS --max-time 3 --resolve "api.area.local:80:${ip}" "http://api.area.local/ping" 2>/dev/null)" ||
        [[ "${ping_body}" != "pong" ]]; then
        last_error="GET http://api.area.local/ping failed"
      elif ! curl -fsS --max-time 3 --resolve "api.area.local:80:${ip}" "http://api.area.local/catalog" >/dev/null 2>&1; then
        last_error="GET http://api.area.local/catalog failed"
      elif ! config_body="$(curl -fsS --max-time 3 --resolve "area.local:80:${ip}" "http://area.local/config.js" 2>/dev/null)"; then
        last_error="GET http://area.local/config.js failed"
      elif [[ "${config_body}" != *"version: \"${version}\""* || "${config_body}" != *"commit: \"${commit}\""* ]]; then
        last_error="/config.js metadata does not match ${version} ${commit}"
      elif ! curl -fsS --max-time 3 --resolve "area.local:80:${ip}" "http://area.local/" >/dev/null 2>&1; then
        last_error="GET http://area.local/ failed"
      else
        return 0
      fi
    fi
    sleep "${CHECK_INTERVAL}"
  done

  echo "Post-deploy check failed: ${last_error}" >&2
  return 1
}

stop_failed_deployment() {
  local patch='{"spec":{"template":{"metadata":{"annotations":{"area.hugoschool.dev/release":"dev","area.hugoschool.dev/commit":"dev","area.hugoschool.dev/deployed-at":"dev"}}}}}'

  echo "Stopping failed backend/frontend deployments because no previous release is recorded." >&2
  if ! kubectl -n "${NAMESPACE}" scale deployment/backend deployment/frontend --replicas=0 >/dev/null; then
    echo "Failed to scale down the failed deployments." >&2
    return 1
  fi
  if ! kubectl -n "${NAMESPACE}" patch deployment backend frontend --type=merge -p "${patch}" >/dev/null; then
    echo "Failed to clear release metadata from the stopped deployments." >&2
    return 1
  fi
  return 0
}

main() {
  if [[ "$#" -gt 1 ]]; then
    usage >&2
    exit 1
  fi

  if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
    usage
    exit 0
  fi
  if [[ "${1:-}" == "--local" ]]; then
    MODE="local"
  elif [[ "${1:-}" == -* ]]; then
    echo "Unknown option: $1" >&2
    usage >&2
    exit 1
  else
    TAG="${1:-}"
  fi

  if [[ ! "${ROLLOUT_TIMEOUT}" =~ ^[1-9][0-9]*(s|m|h)$ ]]; then
    echo "ROLLOUT_TIMEOUT must be a duration such as 180s or 3m." >&2
    exit 1
  fi
  if [[ ! "${CHECK_TIMEOUT}" =~ ^[1-9][0-9]*$ || ! "${CHECK_INTERVAL}" =~ ^[1-9][0-9]*$ ]]; then
    echo "CHECK_TIMEOUT and CHECK_INTERVAL must be positive whole numbers of seconds." >&2
    exit 1
  fi

  if [[ ! -f "${SECRET_ENV}" ]]; then
    echo "Missing ${SECRET_ENV}." >&2
    echo "Copy ${K8S_DIR}/secret.env.example to ${SECRET_ENV} and fill in the values." >&2
    exit 1
  fi

  for command in kubectl minikube curl git jq realpath; do
    if ! command -v "${command}" >/dev/null 2>&1; then
      echo "Missing required command: ${command}" >&2
      exit 1
    fi
  done

if [[ "${MODE}" == "release" ]]; then
  if [[ -z "${TAG}" ]]; then
    if command -v gh >/dev/null 2>&1; then
      TAG="$(gh release view --repo hugoschool/area --json tagName --jq .tagName 2>/dev/null || true)"
    fi
    if [[ -z "${TAG}" ]]; then
      TAG="$(curl -fsSL --max-time 10 https://api.github.com/repos/hugoschool/area/releases/latest 2>/dev/null \
        | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
        | head -n 1 || true)"
    fi
    if [[ -z "${TAG}" ]]; then
      echo "Could not determine the latest release tag. Pass one explicitly, for example: ./k8s/scripts/deploy.sh vX.Y.Z" >&2
      exit 1
    fi
  fi

  if [[ ! "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Invalid release tag '${TAG}'. Expected vX.Y.Z." >&2
    exit 1
  fi

  if [[ -z "${EXPECTED_COMMIT:-}" ]]; then
    EXPECTED_COMMIT="$(resolve_commit "${TAG}" || true)"
  fi
  if [[ ! "${EXPECTED_COMMIT:-}" =~ ^[0-9a-f]{40,64}$ ]]; then
    echo "Could not resolve a commit for release tag '${TAG}'." >&2
    echo "Fetch tags (git fetch --tags origin) or set EXPECTED_COMMIT to the 40-character commit SHA." >&2
    exit 1
  fi
  TARGET_VERSION="${TAG}"
  TARGET_COMMIT="${EXPECTED_COMMIT}"
else
  LOCAL_COMMIT="$(git -C "${REPO_ROOT}" rev-parse --verify HEAD 2>/dev/null || true)"
  if [[ ! "${LOCAL_COMMIT}" =~ ^[0-9a-f]{40,64}$ ]]; then
    echo "Could not resolve current git commit." >&2
    exit 1
  fi
  LOCAL_SHORT="$(git -C "${REPO_ROOT}" rev-parse --short HEAD)"
  if [[ -n "$(git -C "${REPO_ROOT}" status --porcelain --untracked-files=normal)" ]]; then
    LOCAL_DIRTY="true"
  fi
  TARGET_VERSION="local-${LOCAL_SHORT}"
  if [[ "${LOCAL_DIRTY}" == "true" ]]; then
    TARGET_VERSION="${TARGET_VERSION}-dirty"
  fi
  TARGET_COMMIT="${LOCAL_COMMIT}"
  LOCAL_BUILD_ID="$(date -u +%Y%m%d%H%M%S)-$$"
  LOCAL_BACKEND_IMAGE="area-backend:${TARGET_VERSION}-${LOCAL_BUILD_ID}"
  LOCAL_FRONTEND_IMAGE="area-frontend:${TARGET_VERSION}-${LOCAL_BUILD_ID}"
fi

if ! minikube status >/dev/null 2>&1; then
  minikube start
fi
minikube addons enable ingress >/dev/null

if kubectl -n ingress-nginx get deployment ingress-nginx-controller >/dev/null 2>&1; then
  kubectl -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=180s
  kubectl -n ingress-nginx wait --for=condition=Ready pod -l app.kubernetes.io/component=controller --timeout=180s
fi

kubectl apply -f "${K8S_DIR}/namespace.yaml" >/dev/null

if [[ "$(deployment_replicas backend)" != "0" ]]; then
  PREVIOUS_VERSION="$(deployment_annotation backend release)"
  PREVIOUS_COMMIT="$(deployment_annotation backend commit)"
fi
if [[ -z "${PREVIOUS_VERSION}" && "$(deployment_replicas frontend)" != "0" ]]; then
  PREVIOUS_VERSION="$(deployment_annotation frontend release)"
  PREVIOUS_COMMIT="$(deployment_annotation frontend commit)"
fi
if [[ -n "${PREVIOUS_VERSION}" && ( -z "${PREVIOUS_COMMIT}" || ! "${PREVIOUS_COMMIT}" =~ ^[0-9a-f]{40,64}$ ) && "${PREVIOUS_VERSION}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  PREVIOUS_COMMIT="$(resolve_commit "${PREVIOUS_VERSION}" || true)"
fi

if [[ "${MODE}" == "local" ]]; then
  echo "Building backend image ${LOCAL_BACKEND_IMAGE} from the current working tree..." >&2
  if ! minikube image build --all -t "${LOCAL_BACKEND_IMAGE}" \
    --build-opt="build-arg=COMMIT_SHA=${TARGET_COMMIT}" \
    "${REPO_ROOT}/backend"; then
    record_history "failed" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "mode=local commit=${TARGET_COMMIT} reason=backend-image-build-failed"
    echo "Backend image build failed." >&2
    exit 1
  fi
  if ! verify_image_on_all_nodes "${LOCAL_BACKEND_IMAGE}"; then
    record_history "failed" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "mode=local commit=${TARGET_COMMIT} reason=backend-image-missing"
    echo "Backend image is missing on at least one minikube node." >&2
    exit 1
  fi
  echo "Building frontend image ${LOCAL_FRONTEND_IMAGE} from the current working tree..." >&2
  if ! minikube image build --all -t "${LOCAL_FRONTEND_IMAGE}" "${REPO_ROOT}/frontend"; then
    record_history "failed" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "mode=local commit=${TARGET_COMMIT} reason=frontend-image-build-failed"
    echo "Frontend image build failed." >&2
    exit 1
  fi
  if ! verify_image_on_all_nodes "${LOCAL_FRONTEND_IMAGE}"; then
    record_history "failed" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "mode=local commit=${TARGET_COMMIT} reason=frontend-image-missing"
    echo "Frontend image is missing on at least one minikube node." >&2
    exit 1
  fi
fi

if [[ -n "${PREVIOUS_VERSION}" && -n "${PREVIOUS_COMMIT}" && "${PREVIOUS_COMMIT}" =~ ^[0-9a-f]{40,64}$ ]]; then
  if SNAPSHOT_DIR="$(mktemp -d "${TMPDIR:-/tmp}/area-deploy.XXXXXX")" && chmod 700 "${SNAPSHOT_DIR}"; then
    if snapshot_previous_deployment "${SNAPSHOT_DIR}"; then
      SNAPSHOT_AVAILABLE="true"
    else
      echo "warning: could not snapshot the previous deployment state; rollback fallback will only work for a previous published release tag" >&2
    fi
  else
    SNAPSHOT_DIR=""
    echo "warning: could not create snapshot directory; rollback fallback will only work for a previous published release tag" >&2
  fi
fi

MINIKUBE_IP="$(minikube ip)"
START_DETAIL="mode=${MODE} commit=${TARGET_COMMIT}"
if [[ "${MODE}" == "local" && "${LOCAL_DIRTY}" == "true" ]]; then
  START_DETAIL="${START_DETAIL} dirty=true"
fi
record_history "started" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "${START_DETAIL}"

FAILURE=""
if [[ "${MODE}" == "release" ]]; then
  if ! apply_release "${TARGET_VERSION}" "${TARGET_COMMIT}"; then
    FAILURE="rollout failed"
  fi
else
  if ! apply_local "${TARGET_VERSION}" "${TARGET_COMMIT}"; then
    FAILURE="rollout failed"
  fi
fi
if [[ -z "${FAILURE}" ]] && ! check_running_product "${TARGET_VERSION}" "${TARGET_COMMIT}" "${MINIKUBE_IP}"; then
  FAILURE="post-deploy check failed"
fi

if [[ -n "${FAILURE}" ]]; then
  record_history "failed" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "mode=${MODE} commit=${TARGET_COMMIT} reason=${FAILURE}"
  echo "Deployment of ${TARGET_VERSION} failed: ${FAILURE}." >&2

  if [[ -z "${PREVIOUS_VERSION}" || -z "${PREVIOUS_COMMIT}" || ! "${PREVIOUS_COMMIT}" =~ ^[0-9a-f]{40,64}$ ]]; then
    if stop_failed_deployment; then
      record_history "stopped" "${TARGET_VERSION}" "${TARGET_VERSION}" "mode=${MODE} reason=no-previous-release"
    else
      record_history "stop-failed" "${TARGET_VERSION}" "${TARGET_VERSION}" "mode=${MODE} reason=stop-failed"
      echo "Failed to stop the failed deployment automatically; manual cleanup is required." >&2
    fi
    echo "No previous release is recorded; cannot roll back automatically." >&2
    exit 1
  fi

  echo "Rolling back to previous version ${PREVIOUS_VERSION} (${PREVIOUS_COMMIT})..." >&2
  record_history "rollback-started" "${TARGET_VERSION}" "${PREVIOUS_VERSION}" "commit=${PREVIOUS_COMMIT}"
  ROLLBACK_OK="false"
  if [[ "${SNAPSHOT_AVAILABLE}" == "true" ]]; then
    if restore_snapshot "${SNAPSHOT_DIR}"; then
      ROLLBACK_OK="true"
    else
      echo "warning: applying previous deployment snapshot failed" >&2
    fi
  fi
  if [[ "${ROLLBACK_OK}" != "true" ]]; then
    if [[ "${PREVIOUS_VERSION}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "Snapshot unavailable; re-rendering previous release ${PREVIOUS_VERSION} from current manifests." >&2
      if apply_release "${PREVIOUS_VERSION}" "${PREVIOUS_COMMIT}"; then
        ROLLBACK_OK="true"
      fi
    else
      echo "Snapshot unavailable for previous local deployment ${PREVIOUS_VERSION}; cannot re-render local images." >&2
    fi
  fi
  if [[ "${ROLLBACK_OK}" == "true" ]] &&
    check_running_product "${PREVIOUS_VERSION}" "${PREVIOUS_COMMIT}" "${MINIKUBE_IP}"; then
    record_history "rollback-succeeded" "${TARGET_VERSION}" "${PREVIOUS_VERSION}" "commit=${PREVIOUS_COMMIT}"
    echo "Rollback to ${PREVIOUS_VERSION} succeeded." >&2
  else
    record_history "rollback-failed" "${TARGET_VERSION}" "${PREVIOUS_VERSION}" "commit=${PREVIOUS_COMMIT}"
    echo "Rollback to ${PREVIOUS_VERSION} failed; manual intervention is required." >&2
  fi
  exit 1
fi

record_history "success" "${PREVIOUS_VERSION:-none}" "${TARGET_VERSION}" "${START_DETAIL}"
echo
if [[ "${MODE}" == "local" ]]; then
  echo "Local deployment ${TARGET_VERSION} (${TARGET_COMMIT}) is ready."
else
  echo "Deployment of ${TARGET_VERSION} (${TARGET_COMMIT}) is ready."
fi
echo "Running version: http://api.area.local/version"
echo "Deployment history:"
echo "  kubectl -n ${NAMESPACE} get configmap ${HISTORY_CONFIGMAP} -o jsonpath='{.data.history}'"
echo
echo "Make sure both hostnames resolve to the minikube IP:"
echo "  echo '${MINIKUBE_IP} area.local api.area.local' | sudo tee -a /etc/hosts"
echo
echo "Web client: http://area.local"
echo "API:        http://api.area.local"
echo "Version:    http://api.area.local/version"
}

if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
  umask 077
  trap cleanup EXIT
  main "$@"
fi
