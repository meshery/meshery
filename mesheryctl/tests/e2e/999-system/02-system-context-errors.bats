#!/usr/bin/env bats

# Error paths of `mesheryctl system context`. Every test runs against its own
# config file, so the user's ~/.meshery/config.yaml is neither read nor changed.

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    config="$BATS_TEST_TMPDIR/config.yaml"
    config_snapshot="$BATS_TEST_TMPDIR/config.snapshot.yaml"
    cat > "$config" <<'CONFIG'
contexts:
  local:
    endpoint: http://localhost:9081
    token: default
    platform: docker
  second:
    endpoint: http://localhost:9082
    token: default
    platform: docker
  third:
    endpoint: http://localhost:9083
    token: default
    platform: docker
current-context: local
tokens:
  - name: default
    location: auth.json
CONFIG
    cp "$config" "$config_snapshot"
}

run_context() {
    run "$MESHERYCTL_BIN" --config "$config" system context "$@"
}

# Fails with every given message and leaves the config untouched.
assert_context_error() {
    assert_failure
    local message
    for message in "$@"; do
        assert_output --partial "$message"
    done
    assert_files_equal "$config" "$config_snapshot"
}

@test "[cut=System][tg=System Management] mesheryctl system context create rejects a blank context name" {
    run_context create "   "
    assert_context_error \
        "context name cannot be blank"
}

@test "[cut=System][tg=System Management] mesheryctl system context create rejects more than one argument" {
    run_context create first extra
    assert_context_error \
        "only one argument must be provided"
}

@test "[cut=System][tg=System Management] mesheryctl system context create rejects an invalid --platform" {
    run_context create new --platform podman
    assert_context_error \
        "Invalid value for --platform 'podman'"
}

@test "[cut=System][tg=System Management] mesheryctl system context create rejects an invalid component" {
    run_context create new --components not-a-component
    assert_context_error \
        "The component 'not-a-component' is not a valid Meshery component" \
        "mesheryctl-1243"
}

@test "[cut=System][tg=System Management] mesheryctl system context delete rejects a --set context that does not exist" {
    run_context delete local --set missing
    assert_context_error \
        "new context wrongly set" \
        "mesheryctl-1084"
}

@test "[cut=System][tg=System Management] mesheryctl system context delete rejects --set naming the deleted context" {
    run_context delete local --set local
    assert_context_error \
        "choose a new context other than the context being deleted" \
        "mesheryctl-1084"
}

@test "[cut=System][tg=System Management] mesheryctl system context delete --yes requires --set for the current context" {
    # The available contexts are sorted by the command, so their order is stable.
    run_context delete local --yes
    assert_context_error \
        "--set <context> is required with --yes" \
        "second, third" \
        "mesheryctl-1084"
}

@test "[cut=System][tg=System Management] mesheryctl system context view rejects more than one argument" {
    run_context view local second
    assert_context_error \
        "too many arguments specified"
}

@test "[cut=System][tg=System Management] mesheryctl system context view rejects --all with a context name" {
    run_context view local --all
    assert_context_error \
        "--all flag cannot be used when context name is specified"
}

@test "[cut=System][tg=System Management] mesheryctl system context list rejects an argument" {
    run_context list extra
    assert_context_error \
        "too many arguments specified"
}

@test "[cut=System][tg=System Management] mesheryctl system context switch rejects the context already in use" {
    run_context switch local
    assert_context_error \
        "already using context 'local'" \
        "mesheryctl-1084"
}

@test "[cut=System][tg=System Management] mesheryctl system context rejects an invalid subcommand" {
    run_context bogus
    assert_context_error \
        "'bogus' is an invalid command"
}
