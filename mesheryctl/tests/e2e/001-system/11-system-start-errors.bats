#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"

    config="$BATS_TEST_TMPDIR/config.yaml"
    config_snapshot="$BATS_TEST_TMPDIR/config.snapshot.yaml"
    cat > "$config" <<'YAML'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
current-context: local
YAML
    cp "$config" "$config_snapshot"
}

# bats test_tags=system:start
@test "[cut=System][tg=System Management] mesheryctl system start rejects an unsupported platform flag" {
    run "$MESHERYCTL_BIN" --config "$config" system start -p bob
    assert_failure 1
    assert_output --partial "Invalid value for --platform 'bob': valid values are docker kubernetes"
    assert_files_equal "$config" "$config_snapshot"
}

# bats test_tags=system:start
@test "[cut=System][tg=System Management] mesheryctl system start rejects a nonexistent context" {
    run "$MESHERYCTL_BIN" --config "$config" system start -c missing
    assert_failure 1
    assert_output --partial "current context missing does not exist"
    assert_files_equal "$config" "$config_snapshot"
}
