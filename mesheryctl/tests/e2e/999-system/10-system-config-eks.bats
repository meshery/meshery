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

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given legacy authentication and no AWS CLI when running mesheryctl system config eks then an error is displayed" {
    run env MESHERYCTL_EKS_AUTH_MODE=aws bash -c 'printf "us-east-1\nmy-cluster\n" | PATH="$1" "$0" system config eks' "$MESHERYCTL_BIN" "$BATS_TEST_TMPDIR"

    assert_failure
    assert_output --partial "mesheryctl-1236"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given static AWS environment credentials when running mesheryctl system config eks then an error is displayed" {
    printf '#!/bin/sh\nexit 1\n' > "$BATS_TEST_TMPDIR/aws"
    chmod +x "$BATS_TEST_TMPDIR/aws"
    export AWS_ACCESS_KEY_ID=dummy AWS_SECRET_ACCESS_KEY=dummy
    run env -u AWS_SESSION_TOKEN -u AWS_PROFILE -u AWS_DEFAULT_PROFILE \
        -u AWS_CONFIG_FILE -u AWS_SHARED_CREDENTIALS_FILE -u AWS_ACCESS_KEY -u AWS_SECRET_KEY \
        bash -c 'printf "us-east-1\nmy-cluster\n" | PATH="$1" "$0" system config eks' "$MESHERYCTL_BIN" "$BATS_TEST_TMPDIR"

    assert_failure
    assert_output --partial "complete AWS environment credentials cannot be used"
    assert_output --partial "mesheryctl-1238"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given an unknown flag when running mesheryctl system config eks then an error is displayed" {
    run $MESHERYCTL_BIN system config eks --unknown-flag

    assert_failure
    assert_output --partial "unknown flag: --unknown-flag"
}

@test "[TC-1013][cut=Kubernetes Connection][tg=Connection Lifecycle] given --token without a value when running mesheryctl system config eks then an error is displayed" {
    run $MESHERYCTL_BIN system config eks --token

    assert_failure
    assert_output --partial "flag needs an argument: --token"
}
