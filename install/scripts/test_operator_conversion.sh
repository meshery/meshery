#!/usr/bin/env bash
# Run against a fresh disposable cluster. The operator owns cluster-scoped CRDs.
set -euo pipefail
: "${KUBECONFIG:?Set KUBECONFIG to a fresh disposable cluster}"
chart="$(dirname "$0")/../kubernetes/helm/meshery-operator"
for crd in brokers.meshery.io meshsyncs.meshery.io; do
  existing=$(kubectl get crd "$crd" --ignore-not-found -o name)
  [[ -z "$existing" ]] || { echo "Use a fresh cluster: $existing already exists" >&2; exit 1; }
done

helm install conversion-test "$chart" --namespace default --timeout 5m
kubectl -n default rollout status deployment/meshery-operator --timeout=3m
declare -A uids
resources=(brokers/meshery-broker meshsyncs/meshery-meshsync)
read_uid() {
  kubectl get --raw "/apis/meshery.io/$1/namespaces/default/$2" | jq -er '.metadata.uid'
}
for resource in "${resources[@]}"; do
  uids[$resource]=$(read_uid v1alpha2 "$resource")
done
check_conversion() {
  local strategy=$1 resource version current
  for resource in "${resources[@]}"; do
    current=$(kubectl get crd "${resource%/*}.meshery.io" -o jsonpath='{.spec.conversion.strategy}')
    [[ "$current" == "$strategy" ]]
    for version in v1alpha1 v1alpha2; do
      current=$(read_uid "$version" "$resource")
      [[ "$current" == "${uids[$resource]}" ]]
    done
  done
}

check_conversion None
helm upgrade conversion-test "$chart" --namespace default --set webhook.enabled=true --timeout 5m
check_conversion Webhook
helm rollback conversion-test 1 --namespace default --timeout 5m
check_conversion None
helm rollback conversion-test 2 --namespace default --timeout 5m
check_conversion Webhook
