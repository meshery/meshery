#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"
    config="$BATS_TEST_TMPDIR/config.yaml"
    cat > "$config" <<'YAML'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
current-context: local
YAML
    cp "$config" "$config.snapshot"
}

# bats test_tags=system:doctor
@test "[cut=System][tg=System Management] mesheryctl system doctor --help displays usage" {
    run "$MESHERYCTL_BIN" --config "$config" system doctor --help
    assert_success
    assert_line "Usage:"
    assert_line --partial "mesheryctl system doctor [flags]"
    assert_files_equal "$config" "$config.snapshot"
}

# bats test_tags=system:doctor
@test "[cut=System][tg=System Management] mesheryctl system doctor rejects an extra argument" {
    run "$MESHERYCTL_BIN" --config "$config" system doctor extra
    assert_failure 1
    assert_output --partial "too many arguments specified"
    assert_output --partial "Usage: mesheryctl system doctor"
    assert_files_equal "$config" "$config.snapshot"
}

# bats test_tags=system:doctor
@test "[cut=System][tg=System Management] mesheryctl system doctor rejects an unsupported output format" {
    run "$MESHERYCTL_BIN" --config "$config" system doctor --output-format xml
    assert_failure 1
    assert_output --partial 'invalid output format "xml": choose text, json, or yaml'
    assert_files_equal "$config" "$config.snapshot"
}
