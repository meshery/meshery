#!/usr/bin/env bats

# bats file_tags=system:reset

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    export TEST_CONFIG="$BATS_TEST_TMPDIR/config.yaml"
    export FAKE_HOME="$BATS_TEST_TMPDIR/home"
    mkdir -p "$FAKE_HOME/.meshery"
}

# Writes an isolated config with non-default context values. The "local" context
# uses an unsupported platform so a reset that reaches manifest fetching fails
# before any Docker/Kubernetes/network work. The "other" context is used to
# verify unrelated contexts are not modified.
write_reset_fixture_config() {
    cat >"$TEST_CONFIG" <<'YAML'
contexts:
  local:
    endpoint: http://localhost:55555
    token: custom-token
    platform: unsupported
    components:
      - meshery-istio
    channel: edge
    version: v0.0.0-test
    provider: Meshery
  other:
    endpoint: http://localhost:66666
    token: other-token
    platform: unsupported
    components:
      - meshery-linkerd
    channel: edge
    version: v0.0.0-other
    provider: Meshery
current-context: local
tokens:
  - name: custom-token
    location: auth.json
  - name: other-token
    location: auth.json
YAML
}

@test "mesheryctl system reset help displays usage" {
    run "$MESHERYCTL_BIN" system reset --help
    assert_success
    assert_output --partial "Reset Meshery to its default configuration"
    assert_output --partial "mesheryctl system reset"
}

@test "mesheryctl system reset rejects extra positional arguments" {
    write_reset_fixture_config

    run env HOME="$FAKE_HOME" USERPROFILE="$FAKE_HOME" \
        "$MESHERYCTL_BIN" --config "$TEST_CONFIG" system reset unexpected-arg
    assert_failure
    assert_output --partial "this command takes no arguments"
}

@test "mesheryctl system reset confirmation cancellation leaves config unchanged" {
    write_reset_fixture_config
    cp "$TEST_CONFIG" "$BATS_TEST_TMPDIR/config.before.yaml"

    run bash -c "printf 'n\n' | \"\$1\" --config \"\$2\" system reset" -- "$MESHERYCTL_BIN" "$TEST_CONFIG"
    assert_success
    assert_output --partial "Reset aborted."

    run diff -u "$BATS_TEST_TMPDIR/config.before.yaml" "$TEST_CONFIG"
    assert_success
}

@test "mesheryctl system reset --yes resets selected context and preserves platform without manifest download" {
    write_reset_fixture_config

    # HOME/USERPROFILE are isolated so any manifest-path side effects cannot touch
    # a real ~/.meshery. The unsupported platform makes fetchManifests fail before
    # downloading docker-compose/operator manifests or contacting the network.
    run env HOME="$FAKE_HOME" USERPROFILE="$FAKE_HOME" \
        "$MESHERYCTL_BIN" --config "$TEST_CONFIG" system reset --yes
    assert_failure
    assert_output --partial "Meshery resetting"
    assert_output --partial "Current Context: local"
    assert_output --partial "Platform: unsupported"
    assert_output --partial "Unsupported platform"

    run cat "$TEST_CONFIG"
    assert_success
    # Reset applies TemplateContext defaults while preserving the selected context's platform.
    assert_output --partial "endpoint: http://localhost:9081"
    assert_output --partial "token: default"
    assert_output --partial "channel: stable"
    assert_output --partial "version: latest"
    assert_output --partial "platform: unsupported"
    assert_output --partial "current-context: local"
    # The selected context's non-default values must be gone.
    refute_output --partial "http://localhost:55555"
    refute_output --partial "v0.0.0-test"
    # The other context must remain untouched.
    assert_output --partial "endpoint: http://localhost:66666"
    assert_output --partial "token: other-token"
    assert_output --partial "version: v0.0.0-other"

    # The reset context's token field is reset; top-level token registrations are preserved.
    run yq '.contexts.local.token' "$TEST_CONFIG"
    assert_success
    assert_output --partial "default"
}

@test "mesheryctl system reset -c resets only selected context and preserves current-context" {
    write_reset_fixture_config

    run env HOME="$FAKE_HOME" USERPROFILE="$FAKE_HOME" \
        "$MESHERYCTL_BIN" --config "$TEST_CONFIG" system reset -c other --yes
    assert_failure
    assert_output --partial "Current Context: other"
    assert_output --partial "Platform: unsupported"
    assert_output --partial "Unsupported platform"

    run cat "$TEST_CONFIG"
    assert_success
    # Selected context (other) is reset to defaults, platform preserved.
    assert_output --partial "endpoint: http://localhost:9081"
    assert_output --partial "token: default"
    assert_output --partial "channel: stable"
    assert_output --partial "version: latest"
    # Original current-context is preserved (temporary --context does not persist).
    assert_output --partial "current-context: local"
    # The originally current context must keep its non-default values.
    assert_output --partial "endpoint: http://localhost:55555"
    assert_output --partial "token: custom-token"
    assert_output --partial "channel: edge"
    assert_output --partial "version: v0.0.0-test"
    # The selected context's non-default values must be gone.
    refute_output --partial "http://localhost:66666"
    refute_output --partial "v0.0.0-other"

    # The reset context's token field is reset; top-level token registrations are preserved.
    run yq '.contexts.other.token' "$TEST_CONFIG"
    assert_success
    assert_output --partial "default"
}
