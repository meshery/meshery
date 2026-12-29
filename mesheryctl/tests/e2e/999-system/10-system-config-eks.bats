#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given help flag when running mesheryctl system config eks --help then usage information is displayed" {
    run $MESHERYCTL_BIN system config eks --help

    assert_success
    assert_output --partial "Configure Meshery to connect to EKS cluster"
    assert_output --partial "mesheryctl system config eks --token auth.json"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given more than one argument when running mesheryctl system config eks then an error message is displayed" {
    run $MESHERYCTL_BIN system config eks extra-arg

    assert_failure
    assert_output --partial "too many arguments specified"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given legacy auth when running mesheryctl system config eks without aws then the missing executable is reported" {
    MESHERYCTL_EKS_AUTH_MODE=aws PATH=/dev/null run "$MESHERYCTL_BIN" system config eks <<< $'us-west-2\nmeshery-test'

    assert_failure
    assert_output --partial 'exec: "aws": executable file not found in $PATH'
}
