#!/usr/bin/env bats

setup() {
   load "$E2E_HELPERS_PATH/bats_libraries"
	_load_bats_libraries

}

@test "[TC-1036][cut=Kubernetes Connection][tg=Connection Lifecycle] mesheryctl system status display meshery operator running pods" {
    run $MESHERYCTL_BIN system status -y
    assert_success

    assert_line --regexp "meshery-operator.*[[:space:]]Running"

    run kubectl rollout status deployment/meshery-operator -n meshery --timeout=60s
    assert_success
}

@test "mesheryctl system status rejects extra arguments" {
    run $MESHERYCTL_BIN system status extra-arg
    assert_failure
    assert_output --partial "too many arguments specified"
}

@test "mesheryctl system status --verbose shows pod names and IPs" {
    pod=$(kubectl get pods -n meshery --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name} {.items[0].status.podIP}')
    pod_name=${pod% *}
    pod_ip=${pod#* }
    [ -n "$pod_name" ] && [ -n "$pod_ip" ]

    run $MESHERYCTL_BIN system status --verbose -y
    assert_success
    assert_output --regexp "(Pod-Names|POD-NAMES)"
    assert_output --regexp "(Pod-IP|POD-IP)"
    assert_line --regexp "${pod_name}[[:space:]]+${pod_ip}"
}

@test "mesheryctl system status displays the Meshery endpoint" {
    run $MESHERYCTL_BIN system status -y
    assert_success
    assert_line --regexp "^Meshery endpoint is https?://[^[:space:]]+"
}
