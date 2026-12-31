#!/usr/bin/env bats

setup() {
   load "$E2E_HELPERS_PATH/bats_libraries"
	_load_bats_libraries

}

@test "[TC-1036][cut=Kubernetes Connection][tg=Connection Lifecycle] mesheryctl system status display meshery operator running pods" {
    run $MESHERYCTL_BIN system status -y
    assert_success

    assert_line --regexp "meshery(|-(broker|meshsync|operator))"
    assert_line --regexp "Running"
}

@test "mesheryctl system status rejects extra arguments" {
    run $MESHERYCTL_BIN system status extra-arg
    assert_failure
    assert_output --partial "too many arguments specified"
}
