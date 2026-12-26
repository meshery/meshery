#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    load "$E2E_HELPERS_PATH/constants"
    _load_bats_libraries

    # Only needs to be a syntactically valid UUID: every case below fails
    # validation before any request reaches a server.
    VALID_ORG_ID="2d2c0b60-076a-4f0a-8a63-de538570a553"
}

@test "[cut=Environment][tg=Environment Lifecycle] given no flags provided when running mesheryctl environment create then an error message is displayed" {
    run $MESHERYCTL_BIN environment create

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "Invalid value for --orgId ''"
}

@test "[cut=Environment][tg=Environment Lifecycle] given an invalid orgId provided when running mesheryctl environment create --orgId invalid-org-id then an error message is displayed" {
    run $MESHERYCTL_BIN environment create --orgId foo --name test-env --description "e2e test"

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "Invalid value for --orgId 'foo': must be a valid UUID"
}

@test "[cut=Environment][tg=Environment Lifecycle] given missing --name flag when running mesheryctl environment create then an error message is displayed" {
    run $MESHERYCTL_BIN environment create --orgId "$VALID_ORG_ID" --description "e2e test"

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "Invalid value for --name ''"
}

@test "[cut=Environment][tg=Environment Lifecycle] given missing --description flag when running mesheryctl environment create then an error message is displayed" {
    run $MESHERYCTL_BIN environment create --orgId "$VALID_ORG_ID" --name test-env

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "Invalid value for --description ''"
}

@test "[cut=Environment][tg=Environment Lifecycle] given extra positional argument when running mesheryctl environment create then an error message is displayed" {
    run $MESHERYCTL_BIN environment create extra-arg --orgId "$VALID_ORG_ID" --name test-env --description "e2e test"

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "too many arguments specified"
}
