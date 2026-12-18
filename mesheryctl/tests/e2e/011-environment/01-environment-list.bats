#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    load "$E2E_HELPERS_PATH/constants"
    _load_bats_libraries
}

@test "[cut=Environment][tg=Environment Lifecycle] given missing --orgId flag when running mesheryctl environment list then an error message is displayed" {
    run $MESHERYCTL_BIN environment list

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "[ orgId ] isn't specified"
}

@test "[cut=Environment][tg=Environment Lifecycle] given an invalid orgId when running mesheryctl environment list --orgId foo then an error message is displayed" {
    run $MESHERYCTL_BIN environment list --orgId foo

    assert_failure
    assert_output --partial "Error"
    assert_output --partial "invalid orgId: foo"
}
