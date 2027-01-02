#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given help flag when running mesheryctl system config aks --help then usage information is displayed" {
    run $MESHERYCTL_BIN system config aks --help

    assert_success
    assert_output --partial "Configure Meshery to connect to AKS cluster"
    assert_output --partial "mesheryctl system config aks --token auth.json"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given more than one argument when running mesheryctl system config aks then an error message is displayed" {
    run $MESHERYCTL_BIN system config aks extra-arg

    assert_failure
    assert_output --partial "too many arguments specified"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given azure CLI is not installed when running mesheryctl system config aks then an error is displayed" {
    run env PATH="$BATS_TEST_TMPDIR" "$MESHERYCTL_BIN" system config aks

    assert_failure
    assert_output --partial "azure CLI not found"
    assert_output --partial "mesheryctl-1235"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given a failing azure CLI when running mesheryctl system config aks then it is currently reported as not found" {
    # Pins current behavior: any "az version" failure is reported as a missing CLI.
    printf '#!/bin/sh\nexit 1\n' > "$BATS_TEST_TMPDIR/az"
    chmod +x "$BATS_TEST_TMPDIR/az"
    run env PATH="$BATS_TEST_TMPDIR" "$MESHERYCTL_BIN" system config aks

    assert_failure
    assert_output --partial "azure CLI not found"
    assert_output --partial "mesheryctl-1235"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given az cannot fetch credentials when running mesheryctl system config aks then an error is displayed" {
    printf '#!/bin/sh\n[ "$1" = version ]\n' > "$BATS_TEST_TMPDIR/az"
    chmod +x "$BATS_TEST_TMPDIR/az"
    run bash -c 'printf "my-group\nmy-cluster\n" | PATH="$1" "$0" system config aks' "$MESHERYCTL_BIN" "$BATS_TEST_TMPDIR"

    assert_failure
    assert_output --partial "error generating kubeconfig"
    assert_output --partial "mesheryctl-1074"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an unknown flag when running mesheryctl system config aks then an error is displayed" {
    run $MESHERYCTL_BIN system config aks --unknown-flag

    assert_failure
    assert_output --partial "unknown flag: --unknown-flag"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given --token without a value when running mesheryctl system config aks then an error is displayed" {
    run $MESHERYCTL_BIN system config aks --token

    assert_failure
    assert_output --partial "flag needs an argument: --token"
}
