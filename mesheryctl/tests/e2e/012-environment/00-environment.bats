#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    load "$E2E_HELPERS_PATH/constants"
    _load_bats_libraries
}

@test "[cut=Environment][tg=Environment Lifecycle] given --help flag provided when running mesheryctl environment --help displays command usage" {
    run $MESHERYCTL_BIN environment --help

    assert_success
    assert_output --partial "Examples:"
    assert_output --partial "Available Commands:"
}
