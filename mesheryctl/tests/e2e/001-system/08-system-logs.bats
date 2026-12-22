#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    PLATFORM_UNDER_TEST="${MESHERY_PLATFORM:-kubernetes}"
}

# Pod log lines and component errors are Kubernetes-specific; Docker deployments
# print docker compose logs instead.
skip_unless_kubernetes() {
    if [[ "$PLATFORM_UNDER_TEST" != "kubernetes" ]]; then
        skip "system logs pod selection is Kubernetes-specific (platform: $PLATFORM_UNDER_TEST)"
    fi
}

# Waits up to three minutes until no pod in the meshery namespace is Pending.
# With no component named, system logs reads every pod and fails on a container
# that has not started yet, and the operator creates the MeshSync and NATS pods
# shortly after it starts. A timeout is not a failure here: the test then runs
# and reports whatever system logs does.
wait_for_meshery_pods_started() {
    command -v kubectl >/dev/null 2>&1 || return 0
    local deadline=$((SECONDS + 180))
    while [[ -n "$(kubectl -n meshery get pods --field-selector=status.phase=Pending -o name 2>/dev/null)" ]]; do
        if ((SECONDS >= deadline)); then
            return 0
        fi
        sleep 5
    done
}

# Prints the distinct pods that the log lines in $output came from, one per
# line. On Kubernetes, system logs writes each line as
# "<pod>/<container><TAB>|<TAB><message>".
log_source_pods() {
    printf '%s\n' "$output" | awk -F'\t' '$2 == "|" { split($1, source, "/"); print source[1] }' | sort -u
}

@test "[cut=System][tg=System Management] mesheryctl system logs prints Meshery logs" {
    if [[ "$PLATFORM_UNDER_TEST" == "kubernetes" ]]; then
        wait_for_meshery_pods_started
    fi

    run "$MESHERYCTL_BIN" system logs
    assert_success

    assert_output --partial "Starting Meshery logging..."

    if [[ "$PLATFORM_UNDER_TEST" == "kubernetes" ]]; then
        local pods
        pods="$(log_source_pods)"
        if [[ -z "$pods" ]]; then
            fail "expected log lines prefixed with their <pod>/<container> source"
        fi
        assert_line --regexp $'^meshery-[a-z0-9-]+/[a-z0-9.-]+\t\\|\t'
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs meshery prints only the Meshery server pod logs" {
    skip_unless_kubernetes

    run "$MESHERYCTL_BIN" system logs meshery
    assert_success

    local pods
    pods="$(log_source_pods)"
    if [[ "$(printf '%s\n' "$pods" | grep -c .)" -ne 1 ]]; then
        fail "expected logs from exactly one pod, got:"$'\n'"$pods"
    fi
    if [[ "$pods" =~ ^meshery-(operator|broker|meshsync)- ]]; then
        fail "expected the Meshery server pod, got logs from $pods"
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs prints logs for each requested component" {
    skip_unless_kubernetes

    run "$MESHERYCTL_BIN" system logs meshery meshery-operator
    assert_success

    local pods
    pods="$(log_source_pods)"
    if [[ "$(printf '%s\n' "$pods" | grep -c .)" -ne 2 ]]; then
        fail "expected logs from the server and operator pods, got:"$'\n'"$pods"
    fi
    if ! grep -q '^meshery-operator-' <<<"$pods"; then
        fail "expected logs from the meshery-operator pod, got:"$'\n'"$pods"
    fi
    if ! grep -qvE '^meshery-(operator|broker|meshsync)-' <<<"$pods"; then
        fail "expected logs from the Meshery server pod, got:"$'\n'"$pods"
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs --follow keeps streaming until stopped" {
    skip_unless_kubernetes

    # timeout exits with 124 only if the command was still running when the time ran out.
    run timeout --kill-after=5 20 "$MESHERYCTL_BIN" system logs meshery --follow
    assert_equal "$status" 124

    if [[ -z "$(log_source_pods)" ]]; then
        fail "expected --follow to print log lines before it was stopped"
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs rejects a nonexistent component" {
    skip_unless_kubernetes

    run "$MESHERYCTL_BIN" system logs not-a-meshery-component
    assert_failure

    assert_output --partial "pod \"not-a-meshery-component\" specified, does not exist in the 'meshery' namespace"
    refute_output --partial "Starting Meshery logging..."
    if [[ -n "$(log_source_pods)" ]]; then
        fail "expected no log lines for a nonexistent component"
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs rejects a component name that matches several pods" {
    skip_unless_kubernetes

    run "$MESHERYCTL_BIN" system logs mesh
    assert_failure

    assert_output --regexp 'pod "mesh" is ambiguous; matches: meshery-[^,]+, meshery-'
    refute_output --partial "Starting Meshery logging..."
    if [[ -n "$(log_source_pods)" ]]; then
        fail "expected no log lines for an ambiguous component"
    fi
}
