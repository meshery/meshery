#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given no subcommand when running mesheryctl system config then an error message is displayed" {
    run $MESHERYCTL_BIN system config

    assert_failure
    assert_output --partial "name of kubernetes cluster to configure Meshery not provided"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an invalid subcommand when running mesheryctl system config then an error message is displayed" {
    run $MESHERYCTL_BIN system config invalidcloud

    assert_failure
    assert_output --partial "invalid command: \"invalidcloud\""
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given help flag when running mesheryctl system config --help then deprecation warning is displayed" {
    run $MESHERYCTL_BIN system config --help

    assert_success
    assert_output --partial "Command \"config\" is deprecated"
    assert_output --partial "Please use 'mesheryctl connection create --type <k8s-type>' instead"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given help flag when running mesheryctl system config gke --help then usage information is displayed" {
    run $MESHERYCTL_BIN system config gke --help

    assert_success
    assert_output --partial "Configure Meshery to connect to GKE cluster"
    assert_output --partial "mesheryctl system config gke --token auth.json"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given more than one argument when running mesheryctl system config gke then an error message is displayed" {
    run $MESHERYCTL_BIN system config gke extra-arg

    assert_failure
    assert_output --partial "too many arguments specified"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given multiple arguments when running mesheryctl system config then an error message is displayed" {
    run $MESHERYCTL_BIN system config invalid1 invalid2

    assert_failure
    assert_output --partial "expected one argument received multiple arguments"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given no provider when running mesheryctl system config then the supported providers are listed" {
    run $MESHERYCTL_BIN system config

    assert_failure
    assert_output --partial "Usage: mesheryctl system config [aks|eks|gke|minikube]"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an unreachable cluster when running mesheryctl system config gke then an error is displayed" {
    printf '#!/bin/sh\nexit 1\n' > "$BATS_TEST_TMPDIR/kubectl"
    chmod +x "$BATS_TEST_TMPDIR/kubectl"
    run env PATH="$BATS_TEST_TMPDIR:$PATH" "$MESHERYCTL_BIN" system config gke

    assert_failure
    assert_output --partial "failed to connect to Kubernetes API server"
    assert_output --partial "mesheryctl-1237"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an unknown flag when running mesheryctl system config gke then an error is displayed" {
    run $MESHERYCTL_BIN system config gke --unknown-flag

    assert_failure
    assert_output --partial "unknown flag: --unknown-flag"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given --token without a value when running mesheryctl system config gke then an error is displayed" {
    run $MESHERYCTL_BIN system config gke --token

    assert_failure
    assert_output --partial "flag needs an argument: --token"
}
