#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export HOME="$BATS_TEST_TMPDIR"
    config="$HOME/config.yaml"
    # Use a non-alphabetical order to exercise the CLI's sorting.
    cat > "$config" <<'YAML'
contexts:
  zebra:
    endpoint: http://localhost:9081
    platform: docker
  alpha:
    endpoint: http://localhost:9082
    platform: kubernetes
YAML
}

list_contexts() {
    cp "$config" "$HOME/config.snapshot"
    run "$MESHERYCTL_BIN" --config "$config" system context list
    assert_files_equal "$config" "$HOME/config.snapshot"
}

# bats test_tags=system:context
@test "[cut=System][tg=Context] list distinguishes the current context from the sorted options" {
    echo "current-context: zebra" >> "$config"
    list_contexts
    assert_success
    refute_output --partial "mesheryctl system context switch <context name>"
    refute_output --partial "mesheryctl system context create <name>"
    assert_line "Current context: zebra"
    assert_line "Available contexts:"
    listed=$(printf "%s\n" "$output" | grep "^- ")
    assert_equal "$listed" $'- alpha\n- zebra'
}

# bats test_tags=system:context
@test "[cut=System][tg=Context] list offers switch guidance when no context is selected" {
    list_contexts
    assert_success
    assert_line "Current context not set"
    assert_line -- "- alpha"
    assert_line -- "- zebra"
    assert_output --partial "mesheryctl system context switch <context name>"
    refute_output --partial "mesheryctl system context create <name>"
}

# bats test_tags=system:context
@test "[cut=System][tg=Context] list explains how to create the first context" {
    echo '{}' > "$config"
    list_contexts
    assert_success
    assert_output --partial "No contexts available"
    assert_output --partial "mesheryctl system context create <name>"
    refute_output --partial "mesheryctl system context switch <context name>"
}

# bats test_tags=system:context
@test "[cut=System][tg=Context] list keeps a stale selection separate from available contexts" {
    echo "current-context: gone" >> "$config"
    list_contexts
    assert_success
    assert_line "Current context: gone"
    assert_line "Available contexts:"
    assert_line -- "- alpha"
    assert_line -- "- zebra"
    refute_line -- "- gone"
}
