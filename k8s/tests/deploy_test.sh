#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2030,SC2031,SC2034,SC2329
set -euo pipefail

TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${TEST_DIR}/../.." && pwd)"
DEPLOY_SH="${REPO_ROOT}/k8s/scripts/deploy.sh"

# shellcheck source=../scripts/deploy.sh
source "${DEPLOY_SH}"

PASSED=0
FAILED=0
CURRENT=""

fail_test() {
  echo "FAIL (${CURRENT}): $*" >&2
  return 1
}

assert_eq() {
  local actual="$1"
  local expected="$2"
  [[ "${actual}" == "${expected}" ]] ||
    fail_test "expected '${expected}', got '${actual}'"
}

assert_contains() {
  local content="$1"
  local expected="$2"
  [[ "${content}" == *"${expected}"* ]] ||
    fail_test "expected content to contain '${expected}'"
}

assert_not_contains() {
  local content="$1"
  local unexpected="$2"
  [[ "${content}" != *"${unexpected}"* ]] ||
    fail_test "expected content not to contain '${unexpected}'"
}

assert_line_matches() {
  local content="$1"
  local pattern="$2"
  if ! grep -Eq -- "${pattern}" <<<"${content}"; then
    fail_test "expected output to match /${pattern}/"
  fi
}

assert_line_not_matches() {
  local content="$1"
  local pattern="$2"
  if grep -Eq -- "${pattern}" <<<"${content}"; then
    fail_test "expected output not to match /${pattern}/"
  fi
}

run_test() {
  local name="$1"
  local status=0
  CURRENT="${name}"
  set +e
  (set -euo pipefail
    TEST_TMP_PATHS=()
    trap 'cleanup_render_dir; if [[ "${#TEST_TMP_PATHS[@]}" -gt 0 ]]; then rm -rf -- "${TEST_TMP_PATHS[@]}"; fi' EXIT
    "${name}")
  status=$?
  set -e
  if [[ "${status}" -eq 0 ]]; then
    echo "ok - ${name}"
    PASSED=$((PASSED + 1))
  else
    echo "not ok - ${name}"
    FAILED=$((FAILED + 1))
  fi
}

make_k8s_fixture() {
  local dir
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-k8s-test.XXXXXX")"
  cp "${REPO_ROOT}/k8s/"*.yaml "${dir}/"
  cat > "${dir}/secret.env" <<'EOF'
POSTGRES_PASSWORD=fixture-secret
JWT_SECRET=fixture-jwt
EOF
  chmod 600 "${dir}/secret.env"
  printf '%s' "${dir}"
}

render_with_fixture() {
  local fixture="$1"
  local version="$2"
  local commit="$3"
  local backend_image="$4"
  local frontend_image="$5"
  local pull_policy="$6"

  K8S_DIR="${fixture}"
  FRONTEND_CONFIG_SOURCE="${fixture}/frontend-config-configmap.yaml"
  prepare_render_dir "${version}" "${commit}" "${backend_image}" "${frontend_image}" "${pull_policy}"
  kubectl kustomize --load-restrictor=LoadRestrictionsNone "${RENDER_OVERLAY_DIR}"
}

test_render_release_metadata() {
  local fixture rendered
  fixture="$(make_k8s_fixture)"
  TEST_TMP_PATHS+=("${fixture}")

  rendered="$(render_with_fixture "${fixture}" "v1.2.3" \
    "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent")"
  cleanup_render_dir

  assert_line_matches "${rendered}" 'image: "?ghcr\.io/hugoschool/area-backend:v1\.2\.3"?'
  assert_line_matches "${rendered}" 'image: "?ghcr\.io/hugoschool/area-frontend:v1\.2\.3"?'
  assert_line_matches "${rendered}" 'imagePullPolicy: IfNotPresent'
  assert_line_matches "${rendered}" 'APP_VERSION: "?v1\.2\.3"?'
  assert_line_matches "${rendered}" 'area\.hugoschool\.dev/release: "?v1\.2\.3"?'
  assert_line_matches "${rendered}" 'area\.hugoschool\.dev/commit: "?3ef841fd4a3ec540f4644c2eba42098fe71f290a"?'
  assert_line_matches "${rendered}" 'version: "v1\.2\.3",'
  assert_line_matches "${rendered}" 'commit: "3ef841fd4a3ec540f4644c2eba42098fe71f290a",'
  assert_line_matches "${rendered}" 'apiUrl: "http://api\.area\.local",'
  assert_line_matches "${rendered}" 'postgres:18\.7@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328'
  assert_eq "$(grep -Ec 'imagePullPolicy:' <<<"${rendered}")" "2"
  assert_line_not_matches "${rendered}" '^[[:space:]]*APP_VERSION: "?dev"?'
}

test_render_local_metadata() {
  local fixture rendered
  local commit="bb68255dea5257461f8501b8a189f4cdd5994750"
  fixture="$(make_k8s_fixture)"
  TEST_TMP_PATHS+=("${fixture}")

  rendered="$(render_with_fixture "${fixture}" "local-bb68255-dirty" "${commit}" \
    "area-backend:local-bb68255-dirty-20261223201116-1234" \
    "area-frontend:local-bb68255-dirty-20261223201116-1234" "Never")"
  cleanup_render_dir

  assert_line_matches "${rendered}" 'image: "?area-backend:local-bb68255-dirty-20261223201116-1234"?'
  assert_line_matches "${rendered}" 'image: "?area-frontend:local-bb68255-dirty-20261223201116-1234"?'
  assert_line_matches "${rendered}" 'imagePullPolicy: Never'
  assert_line_matches "${rendered}" 'APP_VERSION: "?local-bb68255-dirty"?'
  assert_line_matches "${rendered}" 'area\.hugoschool\.dev/release: "?local-bb68255-dirty"?'
  assert_line_matches "${rendered}" 'version: "local-bb68255-dirty",'
  assert_line_matches "${rendered}" 'commit: "bb68255dea5257461f8501b8a189f4cdd5994750",'
}

test_render_preserves_custom_frontend_api_url() {
  local fixture rendered
  fixture="$(make_k8s_fixture)"
  TEST_TMP_PATHS+=("${fixture}")
  sed -i 's|http://api.area.local|http://custom.area.local|' \
    "${fixture}/frontend-config-configmap.yaml"

  rendered="$(render_with_fixture "${fixture}" "v1.2.3" \
    "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent")"
  cleanup_render_dir

  assert_line_matches "${rendered}" 'apiUrl: "http://custom\.area\.local",'
  assert_line_matches "${rendered}" 'version: "v1\.2\.3",'
}

test_render_cleanup_removes_temp_dir() {
  local fixture dir
  fixture="$(make_k8s_fixture)"
  TEST_TMP_PATHS+=("${fixture}")
  K8S_DIR="${fixture}"
  FRONTEND_CONFIG_SOURCE="${fixture}/frontend-config-configmap.yaml"

  prepare_render_dir "v1.2.3" "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent"
  dir="${RENDER_DIR}"
  [[ -d "${dir}" ]] || fail_test "render directory was not created"
  cleanup_render_dir
  [[ ! -d "${dir}" ]] || fail_test "render directory was not removed"
  assert_eq "${RENDER_DIR}" ""
}

test_render_fails_on_malformed_frontend_config() {
  local fixture
  fixture="$(make_k8s_fixture)"
  TEST_TMP_PATHS+=("${fixture}")
  printf 'data: {}\n' > "${fixture}/frontend-config-configmap.yaml"
  K8S_DIR="${fixture}"
  FRONTEND_CONFIG_SOURCE="${fixture}/frontend-config-configmap.yaml"

  if prepare_render_dir "v1.2.3" "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent" >/dev/null 2>&1; then
    fail_test "prepare_render_dir succeeded with malformed frontend config"
  fi
  assert_eq "${RENDER_DIR}" ""
}

test_post_deploy_check_success() {
  local commit="3ef841fd4a3ec540f4644c2eba42098fe71f290a"
  curl() {
    local last=""
    local arg
    for arg in "$@"; do last="${arg}"; done
    case "${last}" in
      http://api.area.local/version)
        printf '{"version":"v1.2.3","commit":"%s"}' "${commit}"
        ;;
      http://api.area.local/ping) printf 'pong' ;;
      http://api.area.local/catalog) printf '{}' ;;
      http://area.local/config.js)
        printf 'window.__AREA_CONFIG__ = {\n    version: "v1.2.3",\n    commit: "%s",\n};\n' "${commit}"
        ;;
      http://area.local/) return 0 ;;
      *) return 1 ;;
    esac
  }
  CHECK_TIMEOUT=2 CHECK_INTERVAL=0 check_running_product "v1.2.3" "${commit}" "192.0.2.10"
}

test_post_deploy_check_rejects_wrong_metadata() {
  local commit="3ef841fd4a3ec540f4644c2eba42098fe71f290a"
  curl() {
    local last=""
    local arg
    for arg in "$@"; do last="${arg}"; done
    case "${last}" in
      http://api.area.local/version)
        printf '{"version":"v1.2.4","commit":"%s"}' "${commit}"
        ;;
      http://api.area.local/ping) printf 'pong' ;;
      http://api.area.local/catalog) printf '{}' ;;
      http://area.local/config.js)
        printf 'window.__AREA_CONFIG__ = {\n    version: "v1.2.4",\n    commit: "%s",\n};\n' "${commit}"
        ;;
      http://area.local/) return 0 ;;
      *) return 1 ;;
    esac
  }
  CHECK_TIMEOUT=1 CHECK_INTERVAL=0
  if check_running_product "v1.2.3" "${commit}" "192.0.2.10" >/dev/null 2>&1; then
    fail_test "check_running_product accepted wrong version metadata"
  fi
}

test_snapshot_and_restore_order() {
  local dir call_log snap
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-snapshot-test.XXXXXX")"
  call_log="${dir}/calls.log"
  TEST_TMP_PATHS+=("${dir}")
  : > "${call_log}"

  kubectl() {
    printf '%s\n' "$*" >> "${call_log}"
    local args=("$@")
    if [[ "${args[0]:-}" == "-n" ]]; then
      args=("${args[@]:2}")
    fi
    local cmd="${args[0]:-}"
    local joined=" $* "
    case "${cmd}" in
      get)
        if [[ "${joined}" == *"secret/"* ]]; then
          printf '%s\n' '{"apiVersion":"v1","kind":"Secret","metadata":{"name":"area-secrets","namespace":"area","resourceVersion":"42"},"data":{"POSTGRES_PASSWORD":"c2VjcmV0"}}'
        elif [[ "${joined}" == *"configmap/"* ]]; then
          printf '%s\n' '{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"area-config","namespace":"area","resourceVersion":"1"},"data":{"APP_VERSION":"v1.2.2"}},{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"frontend-config","namespace":"area","resourceVersion":"2"},"data":{"config.js":"dev"}}]}'
        elif [[ "${joined}" == *"service/"* || "${joined}" == *"ingress/"* || "${joined}" == *"poddisruptionbudget/"* ]]; then
          printf '%s\n' '{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"Service","metadata":{"name":"backend","namespace":"area","resourceVersion":"3"},"spec":{"ports":[{"port":8080}]}},{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"area","namespace":"area","resourceVersion":"4"}},{"apiVersion":"policy/v1","kind":"PodDisruptionBudget","metadata":{"name":"backend","namespace":"area","resourceVersion":"5"}}]}'
        else
          printf '%s\n' '{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"backend","namespace":"area","resourceVersion":"6","generation":2},"status":{"replicas":2}},{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"frontend","namespace":"area","resourceVersion":"7"},"status":{"replicas":2}},{"apiVersion":"apps/v1","kind":"StatefulSet","metadata":{"name":"postgres","namespace":"area","resourceVersion":"8"},"status":{"replicas":1}}]}'
        fi
        ;;
      apply)
        if [[ "${joined}" == *" -f - "* ]]; then
          cat >/dev/null
        fi
        ;;
      rollout) return 0 ;;
      *) return 0 ;;
    esac
  }

  snap="$(mktemp -d "${dir}/snapshot.XXXXXX")"
  snapshot_previous_deployment "${snap}"
  [[ -f "${snap}/config.json" && -f "${snap}/secret.json" &&
    -f "${snap}/cluster.json" && -f "${snap}/workloads.json" ]] ||
    fail_test "snapshot did not write all expected files"
  jq -e '.kind == "List" and (.items | length) == 2 and
    ([.items[].metadata | has("resourceVersion")] | any | not)' \
    "${snap}/config.json" >/dev/null
  jq -e '.kind == "List" and (.items | length) == 1 and
    (.items[0].metadata | has("resourceVersion") | not)' \
    "${snap}/secret.json" >/dev/null
  jq -e '.kind == "List" and (.items | length) == 3' \
    "${snap}/cluster.json" >/dev/null
  jq -e '.kind == "List" and (.items | length) == 3 and
    ([.items[] | has("status")] | any | not)' \
    "${snap}/workloads.json" >/dev/null

  : > "${call_log}"
  restore_snapshot "${snap}"
  mapfile -t calls < "${call_log}"
  assert_eq "${calls[0]}" "apply -f ${snap}/config.json"
  assert_eq "${calls[1]}" "apply -f ${snap}/secret.json"
  assert_eq "${calls[2]}" "apply -f ${snap}/cluster.json"
  assert_eq "${calls[3]}" "apply -f ${snap}/workloads.json"
  assert_eq "${calls[4]}" "-n area rollout status statefulset/postgres --timeout=${ROLLOUT_TIMEOUT}"
  assert_eq "${calls[5]}" "-n area rollout status deployment/backend --timeout=${ROLLOUT_TIMEOUT}"
  assert_eq "${calls[6]}" "-n area rollout status deployment/frontend --timeout=${ROLLOUT_TIMEOUT}"
}

test_snapshot_fails_when_resource_missing() {
  local dir
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-snapshot-fail.XXXXXX")"
  TEST_TMP_PATHS+=("${dir}")

  kubectl() {
    return 1
  }
  if snapshot_previous_deployment "${dir}"; then
    fail_test "snapshot succeeded although kubectl get failed"
  fi
}

test_stop_failed_deployment() {
  local dir call_log
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-stop-test.XXXXXX")"
  call_log="${dir}/calls.log"
  TEST_TMP_PATHS+=("${dir}")
  : > "${call_log}"

  kubectl() {
    printf '%s\n' "$*" >> "${call_log}"
    return 0
  }

  stop_failed_deployment
  grep -Fq -- "scale deployment/backend deployment/frontend --replicas=0" "${call_log}" ||
    fail_test "stop_failed_deployment did not scale workloads to zero"
  grep -Fq -- "patch deployment backend frontend --type=merge" "${call_log}" ||
    fail_test "stop_failed_deployment did not clear annotations"
  grep -Fq -- '"area.hugoschool.dev/release":"dev"' "${call_log}" ||
    fail_test "stop_failed_deployment patch did not reset release annotation"
}

test_record_history_trims_to_50_lines() {
  local dir call_log history_file existing i entry
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-history-test.XXXXXX")"
  call_log="${dir}/calls.log"
  history_file="${dir}/history-value"
  TEST_TMP_PATHS+=("${dir}")
  : > "${call_log}"

  existing=""
  for i in $(seq 1 55); do
    if [[ -n "${existing}" ]]; then
      existing="${existing}"$'\n'"line${i}"
    else
      existing="line${i}"
    fi
  done
  MOCK_HISTORY="${existing}"
  MOCK_HISTORY_FILE="${history_file}"
  kubectl() {
    printf '%s\n' "$*" >> "${call_log}"
    local args=("$@")
    if [[ "${args[0]:-}" == "-n" ]]; then
      args=("${args[@]:2}")
    fi
    case "${args[0]:-}" in
      get) printf '%s' "${MOCK_HISTORY}" ;;
      create)
        local arg
        for arg in "$@"; do
          if [[ "${arg}" == --from-literal=history=* ]]; then
            printf '%s' "${arg#--from-literal=history=}" > "${MOCK_HISTORY_FILE}"
          fi
        done
        printf 'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: area-deploy-history\n'
        ;;
      apply)
        local joined=" $* "
        if [[ "${joined}" == *" -f - "* ]]; then
          cat >/dev/null
        fi
        ;;
    esac
  }

  entry="$(record_history "failed" "v1.2.3" "v1.2.4" "mode=release")"
  assert_contains "${entry}" " failed from=v1.2.3 to=v1.2.4 mode=release"
  [[ -f "${history_file}" ]] || fail_test "record_history did not write history value"
  assert_eq "$(awk 'END { print NR }' "${history_file}")" "50"
  assert_eq "$(head -n 1 "${history_file}")" "line7"
  assert_not_contains "$(cat "${history_file}")" "line6"
  assert_contains "$(tail -n 1 "${history_file}")" "failed from=v1.2.3 to=v1.2.4 mode=release"
}

test_apply_manifests_uses_overlay_and_cleans_up() {
  local fixture dir call_log rendered_file rendered
  fixture="$(make_k8s_fixture)"
  dir="$(mktemp -d "${TMPDIR:-/tmp}/area-apply-test.XXXXXX")"
  call_log="${dir}/calls.log"
  rendered_file="${dir}/rendered.yaml"
  TEST_TMP_PATHS+=("${fixture}" "${dir}")
  : > "${call_log}"
  K8S_DIR="${fixture}"
  FRONTEND_CONFIG_SOURCE="${fixture}/frontend-config-configmap.yaml"

  kubectl() {
    printf '%s\n' "$*" >> "${call_log}"
    local first="${1:-}"
    if [[ "${first}" == "kustomize" ]]; then
      command kubectl "$@"
      return $?
    fi
    if [[ "${first}" == "apply" ]]; then
      cat > "${rendered_file}"
      return 0
    fi
    return 0
  }

  apply_manifests "v1.2.3" "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent"

  assert_eq "${RENDER_DIR}" ""
  rendered="$(cat "${rendered_file}")"
  assert_line_matches "${rendered}" 'image: "?ghcr\.io/hugoschool/area-backend:v1\.2\.3"?'
  assert_line_matches "${rendered}" 'APP_VERSION: "?v1\.2\.3"?'
  grep -Fq -- "kustomize --load-restrictor=LoadRestrictionsNone" "${call_log}" ||
    fail_test "apply_manifests did not render with kustomize"
  assert_eq "$(grep -c 'rollout status' "${call_log}")" "3"
  grep -Fq -- "-n area rollout status statefulset/postgres" "${call_log}" ||
    fail_test "apply_manifests did not wait for postgres rollout"

  kubectl() {
    local first="${1:-}"
    if [[ "${first}" == "kustomize" ]]; then
      command kubectl "$@"
      return $?
    fi
    if [[ "${first}" == "apply" ]]; then
      cat >/dev/null
      return 1
    fi
    return 0
  }
  if apply_manifests "v1.2.3" "3ef841fd4a3ec540f4644c2eba42098fe71f290a" \
    "ghcr.io/hugoschool/area-backend:v1.2.3" \
    "ghcr.io/hugoschool/area-frontend:v1.2.3" "IfNotPresent" >/dev/null 2>&1; then
    fail_test "apply_manifests succeeded although kubectl apply failed"
  fi
  assert_eq "${RENDER_DIR}" ""
}

test_cli_help_and_unknown_option() {
  local output
  output="$(bash "${DEPLOY_SH}" --help)"
  assert_contains "${output}" "Usage: ./k8s/scripts/deploy.sh"
  if bash "${DEPLOY_SH}" --does-not-exist >/dev/null 2>&1; then
    fail_test "unknown option was accepted"
  fi
}

run_test test_render_release_metadata
run_test test_render_local_metadata
run_test test_render_preserves_custom_frontend_api_url
run_test test_render_cleanup_removes_temp_dir
run_test test_render_fails_on_malformed_frontend_config
run_test test_post_deploy_check_success
run_test test_post_deploy_check_rejects_wrong_metadata
run_test test_snapshot_and_restore_order
run_test test_snapshot_fails_when_resource_missing
run_test test_stop_failed_deployment
run_test test_record_history_trims_to_50_lines
run_test test_apply_manifests_uses_overlay_and_cleans_up
run_test test_cli_help_and_unknown_option

echo
echo "passed: ${PASSED}, failed: ${FAILED}"
[[ "${FAILED}" -eq 0 ]]
