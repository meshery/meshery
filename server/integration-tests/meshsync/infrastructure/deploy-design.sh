#!/usr/bin/env bash
# Deploys a small design through Meshery Server and checks in the cluster that
# its objects arrived with the values of the design, then undeploys it and
# checks that they are gone.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MESHERY_NAMESPACE="${MESHERY_NAMESPACE:-meshery}"
PORT="${PORT:-19081}"
SERVER="http://127.0.0.1:$PORT"
NS="design-deploy-test"
PORT_FORWARD_TRIES="${PORT_FORWARD_TRIES:-30}"
PORT_FORWARD_INTERVAL="${PORT_FORWARD_INTERVAL:-0.5}"
PORT_FORWARD_CURL_TIMEOUT="${PORT_FORWARD_CURL_TIMEOUT:-5}"
REGISTRY_TRIES="${REGISTRY_TRIES:-60}"
REGISTRY_INTERVAL="${REGISTRY_INTERVAL:-5}"
OBJECT_TRIES="${OBJECT_TRIES:-30}"
OBJECT_INTERVAL="${OBJECT_INTERVAL:-1}"
REQUEST_TIMEOUT="${REQUEST_TIMEOUT:-180}"

response=$(mktemp)
payload=$(mktemp)
pf_log=$(mktemp)
pf_pid=""
deployed=0

cleanup() {
  local status=$?
  if [ "$status" -ne 0 ] && [ "$deployed" -eq 1 ]; then
    kubectl delete namespace "$NS" --ignore-not-found --wait=false >&2 || true
  fi
  if [ -n "$pf_pid" ] && kill -0 "$pf_pid" 2>/dev/null; then
    kill "$pf_pid" 2>/dev/null || true
    wait "$pf_pid" 2>/dev/null || true
  fi
  rm -f "$response" "$payload" "$pf_log"
  exit "$status"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $*" >&2
  echo "Last answer of the server:" >&2
  head -c 4000 "$response" >&2
  echo "" >&2
  kubectl --namespace "$NS" get configmap,deployment >&2 || true
  exit 1
}

request() { # method path [curl arguments]
  local method=$1 path=$2
  shift 2
  : > "$response"
  curl -sS --connect-timeout 5 --max-time "$REQUEST_TIMEOUT" -o "$response" -w '%{http_code}' -X "$method" -H 'Cookie: meshery-provider=Local;' "$@" "$SERVER$path" || true
}

expect() { # what, expected, actual
  [ "$2" = "$3" ] || fail "$1 is '$3' in the cluster, the design says '$2'"
  echo "ok: $1 is '$3'"
}

is_not_found() {
  printf '%s\n' "$1" | grep -qF '(NotFound)'
}

wait_present() { # resource description [kubectl scope args...]
  local resource=$1 description=$2
  shift 2
  local try out
  for try in $(seq 1 "$OBJECT_TRIES"); do
    if out=$(kubectl "$@" get "$resource" 2>&1); then
      printf '%s\n' "$out"
      return 0
    fi
    [ "$try" -lt "$OBJECT_TRIES" ] || fail "$description is not in the cluster after $OBJECT_TRIES tries: $out"
    sleep "$OBJECT_INTERVAL"
  done
}

wait_deleted() { # timeout resource [kubectl scope args...]
  local timeout=$1 resource=$2
  shift 2
  local err_out
  if err_out=$(kubectl "$@" get "$resource" 2>&1 >/dev/null); then
    if err_out=$(kubectl "$@" wait --for=delete "$resource" --timeout="$timeout" 2>&1); then
      printf '%s\n' "$err_out"
      return 0
    fi
    if is_not_found "$err_out"; then
      echo "ok: $resource is already deleted"
      return 0
    fi
    fail "$resource is still in the cluster: $err_out"
  elif is_not_found "$err_out"; then
    echo "ok: $resource is already deleted"
    return 0
  else
    fail "failed to check deletion of $resource: $err_out"
  fi
}

kubectl --namespace "$MESHERY_NAMESPACE" port-forward service/meshery "$PORT:9081" > "$pf_log" &
pf_pid=$!

pf_ready=0
for _ in $(seq 1 "$PORT_FORWARD_TRIES"); do
  if ! kill -0 "$pf_pid" 2>/dev/null; then
    wait "$pf_pid" 2>/dev/null || true
    echo "FAIL: kubectl port-forward exited before becoming ready" >&2
    exit 1
  fi
  if grep -qF "Forwarding from 127.0.0.1:$PORT ->" "$pf_log" &&
    curl -sf --connect-timeout 2 --max-time "$PORT_FORWARD_CURL_TIMEOUT" -o /dev/null -H 'Cookie: meshery-provider=Local;' "$SERVER/api/registry/models/kubernetes/components/Namespace?pagesize=1" 2>/dev/null; then
    if ! kill -0 "$pf_pid" 2>/dev/null; then
      wait "$pf_pid" 2>/dev/null || true
      echo "FAIL: kubectl port-forward exited before becoming ready" >&2
      exit 1
    fi
    pf_ready=1
    break
  fi
  sleep "$PORT_FORWARD_INTERVAL"
done
[ "$pf_ready" -eq 1 ] || fail "port-forward to service/meshery on 127.0.0.1:$PORT was not ready in time"

# The server needs the definitions of the design's components before it can deploy it.
for kind in Namespace ConfigMap Deployment; do
  for try in $(seq 1 "$REGISTRY_TRIES"); do
    request GET "/api/registry/models/kubernetes/components/$kind?pagesize=1" > /dev/null
    jq -e --arg kind "$kind" 'any(.components[]?; .component.kind == $kind)' "$response" > /dev/null 2>&1 && break
    [ "$try" -lt "$REGISTRY_TRIES" ] || fail "the registry has no definition for $kind after $REGISTRY_TRIES tries"
    sleep "$REGISTRY_INTERVAL"
  done
  echo "ok: the registry knows $kind (try $try)"
done

jq -Rs '{patternFile: .}' "$SCRIPT_DIR/deploy-design.yaml" > "$payload"

ns_check=""
if ns_check=$(kubectl get namespace "$NS" 2>&1 >/dev/null); then
  fail "namespace $NS already exists; refusing to deploy into or delete it"
elif ! is_not_found "$ns_check"; then
  fail "failed to check whether namespace $NS exists: $ns_check"
fi

echo "Deploying the design..."
deployed=1
code=$(request POST "/api/pattern/deploy?contexts=all" -H 'Content-Type: application/json' --data-binary "@$payload")
echo "server answered $code"
[ "$code" = 200 ] || fail "deploy answered $code"
jq -e '[.. | objects | select(has("IsPrerequisite") and has("Success") and .IsPrerequisite == false)] | length > 0' "$response" > /dev/null || fail "deploy response contained no non-prerequisite component outcomes"
jq -e '[.. | objects | select(has("IsPrerequisite") and has("Success") and .IsPrerequisite == false) | select(.Success != true)] | length == 0' "$response" > /dev/null || fail "deploy reported failed component outcomes"

wait_present "namespace/$NS" "namespace $NS"
wait_present "configmap/settings" "configmap settings" --namespace "$NS"
wait_present "deployment/web" "deployment web" --namespace "$NS"
expect "the ConfigMap's data" hello "$(kubectl --namespace "$NS" get configmap settings -o jsonpath='{.data.greeting}')"
expect "the image" nginx:1.14.2 "$(kubectl --namespace "$NS" get deployment web -o jsonpath='{.spec.template.spec.containers[0].image}')"
expect "the number of replicas" 2 "$(kubectl --namespace "$NS" get deployment web -o jsonpath='{.spec.replicas}')"

echo "Undeploying the design..."
code=$(request DELETE "/api/pattern/deploy?contexts=all" -H 'Content-Type: application/json' --data-binary "@$payload")
echo "server answered $code"
[ "$code" = 200 ] || fail "undeploy answered $code"

for object in configmap/settings deployment/web; do
  wait_deleted 60s "$object" --namespace "$NS"
done
wait_deleted 120s "namespace/$NS"
deployed=0
echo "ok: the design was deployed, matched and removed"
