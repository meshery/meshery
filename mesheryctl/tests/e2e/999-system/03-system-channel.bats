#!/usr/bin/env bats

# `mesheryctl system channel`. Every test runs against its own config file, so
# the user's ~/.meshery/config.yaml is neither read nor changed. No test needs a
# running Meshery deployment.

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
    channel: stable
    version: latest
  second:
    endpoint: http://localhost:9082
    token: default
    platform: docker
    channel: edge
    version: latest
current-context: local
tokens:
  - name: default
    location: auth.json
CONFIG
    cp "$config" "$config_snapshot"
}

run_channel() {
    run "$MESHERYCTL_BIN" --config "$config" system channel "$@"
}

# Fails with every given message and leaves the config untouched.
assert_channel_error() {
    assert_failure
    local message
    for message in "$@"; do
        assert_output --partial "$message"
    done
    assert_files_equal "$config" "$config_snapshot"
}

# Puts every context on the same channel, so that a test can tell which one
# `channel set` changed.
use_channel_everywhere() {
    sed "s/channel: .*/channel: $1/" "$config" > "$config.tmp"
    mv "$config.tmp" "$config"
}

# Checks what `channel view` reports for a context.
assert_channel_of() {
    run_channel view --context "$1"
    assert_success
    assert_output --partial "Context: $1"
    assert_equal "$(grep -c '^Context: ' <<<"$output")" 1
    assert_output --partial "Channel: $2"
    assert_output --partial "Version: latest"
}

@test "[cut=System][tg=System Management] mesheryctl system channel view shows the current context" {
    run_channel view
    assert_success
    assert_output --partial "Context: local"
    assert_output --partial "Channel: stable"
    assert_output --partial "Version: latest"
    refute_output --partial "Context: second"
}

@test "[cut=System][tg=System Management] mesheryctl system channel view --all shows every context" {
    run_channel view --all
    assert_success
    assert_output --partial "Context: local"
    assert_output --partial "Context: second"
    assert_output --partial "Current Context: local"
}

@test "[cut=System][tg=System Management] mesheryctl system channel view rejects an argument" {
    run_channel view local
    assert_channel_error \
        "No argument expected."
}

@test "[cut=System][tg=System Management] mesheryctl system channel set edge updates the current context only" {
    use_channel_everywhere stable

    run_channel set edge
    assert_success
    assert_output --partial "Channel set to edge-latest"

    assert_channel_of local edge
    assert_channel_of second stable
}

@test "[cut=System][tg=System Management] mesheryctl system channel set stable updates the context given by --context" {
    use_channel_everywhere edge

    run_channel set stable --context second
    assert_success
    assert_output --partial "Channel set to stable-latest"

    assert_channel_of second stable
    assert_channel_of local edge
}

@test "[cut=System][tg=System Management] mesheryctl system channel set requires a release channel" {
    run_channel set
    assert_channel_error \
        "A release channel is required."
}

@test "[cut=System][tg=System Management] mesheryctl system channel set rejects more than one argument" {
    run_channel set stable edge
    assert_channel_error \
        "Only one release channel can be specified as an argument."
}

@test "[cut=System][tg=System Management] mesheryctl system channel set rejects an invalid channel" {
    run_channel set nightly
    assert_channel_error \
        "Unable to set release channel to nightly"
}

@test "[cut=System][tg=System Management] mesheryctl system channel set rejects a pinned edge version" {
    run_channel set edge-v1.0.0
    assert_channel_error \
        "Unable to set edge release channel to v1.0.0"
}

@test "[cut=System][tg=System Management] mesheryctl system channel switch requires a release channel" {
    run_channel switch
    assert_channel_error \
        "A release channel is required."
}

@test "[cut=System][tg=System Management] mesheryctl system channel switch rejects an invalid channel" {
    run_channel switch nightly --yes
    assert_channel_error \
        "Unable to set release channel to nightly"
}

@test "[cut=System][tg=System Management] mesheryctl system channel rejects an invalid subcommand" {
    run_channel bogus
    assert_channel_error \
        "'bogus' is an invalid subcommand"
}
