#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    REAL_KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"
    REAL_KUBERNETES_SERVICE_HOST="${KUBERNETES_SERVICE_HOST:-}"
    REAL_KUBERNETES_SERVICE_PORT="${KUBERNETES_SERVICE_PORT:-}"
    export HOME="$BATS_TEST_TMPDIR"
    export KUBECONFIG="$BATS_TEST_TMPDIR/missing-kubeconfig"
    # MeshKit checks in-cluster env vars before KUBECONFIG (matching stop_test.go / check_test.go).
    unset KUBERNETES_SERVICE_HOST KUBERNETES_SERVICE_PORT

    config="$BATS_TEST_TMPDIR/config.yaml"
    config_snapshot="$BATS_TEST_TMPDIR/config.snapshot.yaml"
    cat > "$config" <<'EOF'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
  k8s:
    endpoint: http://localhost:9082
    platform: kubernetes
    provider: Meshery
current-context: local
EOF
    cp "$config" "$config_snapshot"
}

assert_config_unchanged() {
    assert_files_equal "$config" "$config_snapshot"
}

assert_restart_error() {
    assert_failure 1
    assert_output --partial "$1"
    if [[ -n "${2:-}" ]]; then
        assert_output --partial "$2"
    fi
    assert_config_unchanged
}

require_live_k8s_meshery() {
    local platform="${MESHERY_PLATFORM:-kubernetes}"
    if [[ "$platform" != "kubernetes" ]]; then
        skip "system restart confirmation abort test is Kubernetes-specific (platform: $platform)"
    fi
    type -P kubectl >/dev/null || skip "kubectl is required for this test"

    export KUBECONFIG="$REAL_KUBECONFIG"
    if [[ -n "$REAL_KUBERNETES_SERVICE_HOST" ]]; then
        export KUBERNETES_SERVICE_HOST="$REAL_KUBERNETES_SERVICE_HOST"
    fi
    if [[ -n "$REAL_KUBERNETES_SERVICE_PORT" ]]; then
        export KUBERNETES_SERVICE_PORT="$REAL_KUBERNETES_SERVICE_PORT"
    fi

    local lookup_err_file="$BATS_TEST_TMPDIR/kubectl-lookup.err"
    local lookup_err
    if ! deployment_uid="$(meshery_deployment_uid 2>"$lookup_err_file")"; then
        lookup_err="$(awk 'NF { line=$0 } END { print line }' "$lookup_err_file" | tr '\r' ' ' | sed 's/  */ /g; s/^ //; s/ $//')"
        skip "Meshery deployment is unavailable in the meshery namespace (${lookup_err:-lookup failed})"
    fi
    [[ -n "$deployment_uid" ]] || skip "Meshery deployment UID is unavailable"

    # kubectl merges path lists, but mesheryctl opens KUBECONFIG as one file.
    if [[ "$KUBECONFIG" == *:* ]]; then
        local merged_config="$BATS_TEST_TMPDIR/active-kubeconfig"
        (umask 077 && kubectl config view --minify --flatten > "$merged_config") || return 1
        export KUBECONFIG="$merged_config"
    fi
}

teardown() {
    rm -f "$BATS_TEST_TMPDIR/active-kubeconfig" "$BATS_TEST_TMPDIR/kubectl-lookup.err"
}

meshery_deployment_uid() {
    command kubectl --request-timeout=15s -n meshery get deployment/meshery -o jsonpath='{.metadata.uid}'
}

assert_restart_unchanged() {
    assert_config_unchanged
    local current_uid
    current_uid="$(meshery_deployment_uid)" || return 1
    assert_equal "$current_uid" "$deployment_uid"
}

run_restart_with_stdin() {
    local input="$1"
    shift
    if [[ -z "$input" ]]; then
        "$MESHERYCTL_BIN" "$@" </dev/null
    else
        printf '%s\n' "$input" | "$MESHERYCTL_BIN" "$@"
    fi
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart --help displays usage and flags" {
    run "$MESHERYCTL_BIN" --config "$config" system restart --help
    assert_success
    assert_output --partial "Restart all Meshery containers / pods."
    assert_output --partial "Usage:"
    assert_output --partial "mesheryctl system restart"
    assert_output --partial "--skip-update"
    assert_output --partial "--provider"
    assert_config_unchanged
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects an unexpected positional argument" {
    run "$MESHERYCTL_BIN" --config "$config" system restart unexpected-arg
    assert_restart_error \
        "too many arguments specified" \
        "Usage: mesheryctl system restart [flags]"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects multiple positional arguments" {
    run "$MESHERYCTL_BIN" --config "$config" system restart first second
    assert_restart_error \
        "too many arguments specified" \
        "Usage: mesheryctl system restart [flags]"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects an invalid --skip-update flag value" {
    run "$MESHERYCTL_BIN" --config "$config" system restart --skip-update=notabool
    assert_restart_error "invalid argument \"notabool\" for \"--skip-update\" flag"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects a missing --config file" {
    local missing_config="$BATS_TEST_TMPDIR/nonexistent-config.yaml"
    run "$MESHERYCTL_BIN" --config "$missing_config" system restart
    assert_restart_error "Unable to read the meshconfig file"
    assert_file_not_exists "$missing_config"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects a nonexistent context" {
    run "$MESHERYCTL_BIN" --config "$config" system restart -c missing
    assert_restart_error "current context missing does not exist"

    run "$MESHERYCTL_BIN" --config "$config" system restart --context missing
    assert_restart_error "current context missing does not exist"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart fails Kubernetes preflight when kubeconfig is missing" {
    run "$MESHERYCTL_BIN" --config "$config" system restart -c k8s
    assert_restart_error "The Kubernetes cluster is not accessible."
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart rejects an unsupported platform" {
    # Isolate in a separate file because start()'s prepareStartContext rewrites
    # the config file via UpdateContextInConfig before checking currCtx.GetPlatform().
    local unsupported_config="$BATS_TEST_TMPDIR/unsupported-config.yaml"
    cat > "$unsupported_config" <<'EOF'
contexts:
  local:
    endpoint: http://localhost:9081
    platform: invalidplatform
    provider: Meshery
current-context: local
EOF
    run "$MESHERYCTL_BIN" --config "$unsupported_config" system restart
    assert_failure 1
    assert_output --partial "the platform invalidplatform is not supported currently"
    assert_config_unchanged

    # prepareStartContext re-serializes YAML formatting in-place rather than leaving
    # bytes identical, so verify the fixture still parses with its context intact.
    assert_file_exists "$unsupported_config"
    run "$MESHERYCTL_BIN" --config "$unsupported_config" system context view
    assert_success
    assert_output --partial "Current Context: local"
    assert_output --partial "endpoint: http://localhost:9081"
    assert_output --partial "platform: invalidplatform"
    assert_output --partial "provider: Meshery"
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart aborts on Kubernetes when confirmation is declined" {
    require_live_k8s_meshery

    run run_restart_with_stdin "n" --config "$config" system restart -c k8s
    assert_success
    assert_output --partial "Meshery deployments will be deleted from your cluster. Are you sure you want to continue"
    assert_output --partial "Restart aborted."
    refute_output --partial "Restarting Meshery..."
    assert_restart_unchanged
}

# bats test_tags=system:restart
@test "[cut=System][tg=System Management] mesheryctl system restart fails without restarting on non-interactive confirmation EOF" {
    require_live_k8s_meshery

    run run_restart_with_stdin "" --config "$config" system restart -c k8s
    assert_failure 1
    assert_output --partial "Meshery deployments will be deleted from your cluster. Are you sure you want to continue"
    refute_output --partial "Restarting Meshery..."
    assert_restart_unchanged
}
