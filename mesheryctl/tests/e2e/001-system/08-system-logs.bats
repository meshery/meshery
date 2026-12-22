#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    PLATFORM_UNDER_TEST="${MESHERY_PLATFORM:-kubernetes}"
}

# Pod log lines and component errors are Kubernetes-specific; Docker deployments
# print docker compose logs instead. The expected pods come from kubectl, so it
# is required too.
skip_unless_kubernetes() {
    if [[ "$PLATFORM_UNDER_TEST" != "kubernetes" ]]; then
        skip "system logs pod selection is Kubernetes-specific (platform: $PLATFORM_UNDER_TEST)"
    fi
    command -v kubectl >/dev/null 2>&1 || skip "kubectl is required for this test"
}

# Waits up to three minutes until no pod in the meshery namespace is Pending.
# With no component named, system logs reads every pod and fails on a container
# that has never been created ("waiting to start"), and the operator creates
# the MeshSync and NATS pods shortly after it starts. Pending is the right
# condition: a pod leaves it only once all of its containers exist, and from
# then on each container has logs, including a crash-looping one's last run.
# Waiting for Ready instead would block on an unready pod whose logs system logs
# reads fine. A timeout is not a failure here: the test then runs and reports
# whatever system logs does.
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

# Prints, sorted, the pods a Deployment selects with its own label selector.
# This identifies a component's pods independently of how system logs matches
# component names.
deployment_pods() {
    local selector
    selector="$(kubectl -n meshery get deployment "$1" \
        -o go-template='{{range $k, $v := .spec.selector.matchLabels}}{{$k}}={{$v}},{{end}}')" || return 1
    kubectl -n meshery get pods -l "${selector%,}" \
        -o go-template='{{range .items}}{{.metadata.name}}{{"\n"}}{{end}}' | sort -u
}

# Prints, sorted, the pods in the meshery namespace whose names contain $1.
namespace_pods_matching() {
    kubectl -n meshery get pods -o go-template='{{range .items}}{{.metadata.name}}{{"\n"}}{{end}}' \
        | grep -F -- "$1" | sort -u
}

# Prints, sorted, the distinct pods that the log lines in $output came from.
# On Kubernetes, system logs writes each line as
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

    if [[ "$PLATFORM_UNDER_TEST" == "kubernetes" ]] && command -v kubectl >/dev/null 2>&1; then
        local server_pod
        server_pod="$(deployment_pods meshery)"
        if ! grep -qxF -- "$server_pod" <<<"$(log_source_pods)"; then
            fail "expected log lines from the Meshery server pod $server_pod, got sources:"$'\n'"$(log_source_pods)"
        fi
    fi
}

@test "[cut=System][tg=System Management] mesheryctl system logs meshery prints only the Meshery server pod logs" {
    skip_unless_kubernetes

    local expected
    expected="$(deployment_pods meshery)"
    if [[ -z "$expected" ]]; then
        fail "no pods found for deployment/meshery in the meshery namespace"
    fi

    run "$MESHERYCTL_BIN" system logs meshery
    assert_success

    assert_equal "$(log_source_pods)" "$expected"
}

@test "[cut=System][tg=System Management] mesheryctl system logs prints logs for each requested component" {
    skip_unless_kubernetes

    local server_pod operator_pod
    server_pod="$(deployment_pods meshery)"
    operator_pod="$(deployment_pods meshery-operator)"
    if [[ "$(grep -c . <<<"$server_pod")" -ne 1 || "$(grep -c . <<<"$operator_pod")" -ne 1 ]]; then
        fail "expected one meshery and one meshery-operator pod, found:"$'\n'"$server_pod"$'\n'"$operator_pod"
    fi

    # Each name must select its own component; the meshery case is the test above.
    run "$MESHERYCTL_BIN" system logs meshery-operator
    assert_success
    assert_equal "$(log_source_pods)" "$operator_pod"

    run "$MESHERYCTL_BIN" system logs meshery meshery-operator
    assert_success
    assert_equal "$(log_source_pods)" "$(printf '%s\n%s\n' "$server_pod" "$operator_pod" | sort -u)"
}

@test "[cut=System][tg=System Management] mesheryctl system logs --follow keeps streaming until stopped" {
    skip_unless_kubernetes

    # timeout exits with 124 only if the command was still running when the time ran out.
    run timeout --kill-after=5 20 "$MESHERYCTL_BIN" system logs meshery --follow
    assert_equal "$status" 124

    assert_equal "$(log_source_pods)" "$(deployment_pods meshery)"
}

@test "[cut=System][tg=System Management] mesheryctl system logs rejects a nonexistent component" {
    skip_unless_kubernetes

    if [[ -n "$(namespace_pods_matching not-a-meshery-component)" ]]; then
        fail "precondition: a pod named like not-a-meshery-component exists in the meshery namespace"
    fi

    run "$MESHERYCTL_BIN" system logs not-a-meshery-component
    assert_failure

    assert_output --partial "pod \"not-a-meshery-component\" specified, does not exist in the 'meshery' namespace"
    refute_output --partial "Starting Meshery logging..."
    assert_equal "$(log_source_pods)" ""
}

@test "[cut=System][tg=System Management] mesheryctl system logs rejects a component name that matches several pods" {
    skip_unless_kubernetes

    local expected
    expected="$(namespace_pods_matching mesh)"
    if [[ "$(grep -c . <<<"$expected")" -lt 2 ]]; then
        fail "precondition: expected at least two pods containing \"mesh\", found:"$'\n'"$expected"
    fi

    run "$MESHERYCTL_BIN" system logs mesh
    assert_failure

    assert_output --partial 'pod "mesh" is ambiguous; matches: '
    local listed
    listed="$(sed -n 's/.*is ambiguous; matches: //p' <<<"$output" | tr ',' '\n' | sed 's/^ *//; s/ *$//' | sort -u)"
    assert_equal "$listed" "$expected"
    refute_output --partial "Starting Meshery logging..."
    assert_equal "$(log_source_pods)" ""
}
