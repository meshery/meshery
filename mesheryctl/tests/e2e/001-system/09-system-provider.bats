#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"
    config="$BATS_TEST_TMPDIR/config.yaml"
    config_snapshot="$BATS_TEST_TMPDIR/config.snapshot.yaml"
    cat > "$config" <<'EOF'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
  alpha:
    endpoint: http://localhost:9082
    platform: kubernetes
    provider: Local
current-context: local
EOF
    cp "$config" "$config_snapshot"
}

assert_config_unchanged() {
    assert_files_equal "$config" "$config_snapshot"
}

assert_provider_error() {
    assert_failure 1
    assert_output --partial "$1"
    if [[ -n "${2:-}" ]]; then
        assert_output --partial "$2"
    fi
    assert_config_unchanged
}

assert_context_settings() {
    local ctx="$1" endpoint="$2" platform="$3" expected_provider="${4:-}"
    run "$MESHERYCTL_BIN" --config "$config" system context view -c "$ctx"
    assert_success
    # The fixture's current context is local; no test here switches it.
    if [[ "$ctx" == "local" ]]; then
        assert_line "Current Context: $ctx"
    else
        assert_line "Context: $ctx"
    fi
    assert_line "endpoint: $endpoint"
    assert_line "platform: $platform"
    if [[ -n "$expected_provider" ]]; then
        assert_line "provider: $expected_provider"
    else
        refute_line --regexp '^provider:'
    fi
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider fails without a subcommand" {
    run "$MESHERYCTL_BIN" --config "$config" system provider
    assert_provider_error \
        "please specify a flag or subcommand" \
        "Use 'mesheryctl system provider --help' to display user guide."
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider rejects an unknown subcommand" {
    run "$MESHERYCTL_BIN" --config "$config" system provider unknown
    assert_provider_error \
        "'unknown' is an invalid subcommand" \
        "Use 'mesheryctl system provider --help' to display usage guide."
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider view displays the active context provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider view
    assert_success
    assert_output $'Context: local\nProvider: Meshery'
    assert_config_unchanged
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider view -c displays the selected context provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider view -c alpha
    assert_success
    assert_output $'Context: alpha\nProvider: Local'
    assert_config_unchanged
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider view --all lists sorted contexts and active context" {
    run "$MESHERYCTL_BIN" --config "$config" system provider view --all
    assert_success
    assert_output $'Context: alpha\nProvider: Local\n\nContext: local\nProvider: Meshery\n\nCurrent Context: local'

    run "$MESHERYCTL_BIN" --config "$config" system provider view --context alpha --all
    assert_success
    # --context is a view-only override: it must not persist to the config.
    assert_output $'Context: alpha\nProvider: Local\n\nContext: local\nProvider: Meshery\n\nCurrent Context: alpha'
    assert_config_unchanged
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider view rejects a nonexistent context" {
    run "$MESHERYCTL_BIN" --config "$config" system provider view --context missing
    assert_provider_error "current context missing does not exist"
    refute_output --partial "Context:"

    run "$MESHERYCTL_BIN" --config "$config" system provider view --context missing --all
    assert_provider_error "current context missing does not exist"
    refute_output --partial "Context:"
    refute_output --partial "Current Context:"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider view rejects extra arguments" {
    run "$MESHERYCTL_BIN" --config "$config" system provider view extra
    assert_provider_error "too many arguments specified" "Usage: mesheryctl system provider view"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects a missing provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set
    assert_provider_error "provider not specified" "Usage: mesheryctl system provider set [provider]"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects a whitespace-only provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set "   "
    assert_provider_error "provider not specified" "Usage: mesheryctl system provider set [provider]"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider set rejects extra providers" {
    run "$MESHERYCTL_BIN" --config "$config" system provider set first second
    assert_provider_error "too many arguments" "Usage: mesheryctl system provider set [provider]"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider reset clears the active context provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider reset
    assert_success
    assert_output --partial "Provider has been reset."

    run "$MESHERYCTL_BIN" --config "$config" system provider view --all
    assert_success
    assert_output --regexp $'^Context: alpha\nProvider: Local\n\nContext: local\nProvider:[[:blank:]]*\n\nCurrent Context: local$'

    assert_context_settings "local" "http://localhost:9081" "docker"
    assert_context_settings "alpha" "http://localhost:9082" "kubernetes" "Local"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider reset -c clears only the targeted context provider" {
    run "$MESHERYCTL_BIN" --config "$config" system provider reset -c alpha
    assert_success
    assert_output --partial "Provider has been reset."

    run "$MESHERYCTL_BIN" --config "$config" system provider view --all
    assert_success
    assert_output --regexp $'^Context: alpha\nProvider:[[:blank:]]*\n\nContext: local\nProvider: Meshery\n\nCurrent Context: local$'

    assert_context_settings "alpha" "http://localhost:9082" "kubernetes"
    assert_context_settings "local" "http://localhost:9081" "docker" "Meshery"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider reset rejects a nonexistent context" {
    run "$MESHERYCTL_BIN" --config "$config" system provider reset --context missing
    assert_provider_error "current context missing does not exist"
}

# bats test_tags=system:provider
@test "[cut=System][tg=Provider Management] mesheryctl system provider reset rejects extra arguments" {
    run "$MESHERYCTL_BIN" --config "$config" system provider reset extra
    assert_provider_error "too many arguments specified" "Usage: mesheryctl system provider reset"
}
