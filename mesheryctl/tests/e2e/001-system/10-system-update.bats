#!/usr/bin/env bats

# Check command-line validation without pulling images or updating a cluster.
setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"
    config="$HOME/config.yaml"
    cat > "$config" <<'YAML'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Local
current-context: local
YAML
    cp "$config" "$HOME/config.snapshot"
}

# bats test_tags=system:update
@test "[cut=System][tg=Update] system update help documents the skip-reset flag" {
    run "$MESHERYCTL_BIN" --config "$config" system update --help
    assert_success
    assert_output --partial "mesheryctl system update [flags]"
    assert_line --regexp '^[[:space:]]+--skip-reset[[:space:]]+.*skip checking for new Meshery manifest files'
    assert_files_equal "$config" "$HOME/config.snapshot"
}

# bats test_tags=system:update
@test "[cut=System][tg=Update] system update rejects a positional version before updating" {
    run "$MESHERYCTL_BIN" --config "$config" system update v1.0.0
    assert_failure 1
    assert_output --partial "too many arguments specified"
    assert_output --partial "Usage: mesheryctl system update [flags]"
    refute_output --partial "Updating Meshery..."
    assert_files_equal "$config" "$HOME/config.snapshot"
}

# bats test_tags=system:update
@test "[cut=System][tg=Update] system update rejects an invalid skip-reset value" {
    run "$MESHERYCTL_BIN" --config "$config" system update --skip-reset=invalid
    assert_failure 1
    assert_output --partial 'invalid argument "invalid" for "--skip-reset" flag'
    refute_output --partial "Updating Meshery..."
    assert_files_equal "$config" "$HOME/config.snapshot"
}
