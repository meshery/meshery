#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given help flag when running mesheryctl system config minikube --help then usage information is displayed" {
    run $MESHERYCTL_BIN system config minikube --help

    assert_success
    assert_output --partial "Configure Meshery to connect to minikube cluster"
    assert_output --partial "mesheryctl system config minikube --token auth.json"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given more than one argument when running mesheryctl system config minikube then an error message is displayed" {
    run $MESHERYCTL_BIN system config minikube extra-arg

    assert_failure
    assert_output --partial "too many arguments specified"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given no kubeconfig when running mesheryctl system config minikube then an error is displayed" {
    run env HOME="$BATS_TEST_TMPDIR" KUBECONFIG="$BATS_TEST_TMPDIR/missing" "$MESHERYCTL_BIN" system config minikube

    assert_failure
    assert_output --partial "could not find the default kube config"
    assert_output --partial "mesheryctl-1239"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an unknown flag when running mesheryctl system config minikube then an error is displayed" {
    run $MESHERYCTL_BIN system config minikube --unknown-flag

    assert_failure
    assert_output --partial "unknown flag: --unknown-flag"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given --token without a value when running mesheryctl system config minikube then an error is displayed" {
    run $MESHERYCTL_BIN system config minikube --token

    assert_failure
    assert_output --partial "flag needs an argument: --token"
}
