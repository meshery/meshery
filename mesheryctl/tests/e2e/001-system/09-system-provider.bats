#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"
    config="$BATS_TEST_TMPDIR/config.yaml"
    cat > "$config" <<'EOF'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
current-context: local
EOF
}

assert_provider_set_error() {
    assert_failure 1
    assert_output --partial "$1"
    assert_output --partial "Usage: mesheryctl system provider set [provider]"
    assert_file_contains "$config" '^[[:space:]]*provider: Meshery$'
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects a missing provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set
    assert_provider_set_error "provider not specified"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects a whitespace-only provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set "   "
    assert_provider_set_error "provider not specified"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects extra providers" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set first second
    assert_provider_set_error "too many arguments"
}
