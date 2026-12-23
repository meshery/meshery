#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    PLATFORM_UNDER_TEST="${MESHERY_PLATFORM:-kubernetes}"

    # Every Kubernetes test waits on its own, so none depends on running after
    # another one, including in a filtered run.
    if [[ "$PLATFORM_UNDER_TEST" == "kubernetes" ]]; then
        wait_for_meshery_pods_started || fail "kubectl could not list the pods in the meshery namespace"
    fi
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
# system logs fails on a selected container that has never been created
# ("waiting to start"), and the operator creates the MeshSync and NATS pods
# shortly after it starts. Pending is the right
# condition: a pod leaves it only once all of its containers exist, and from
# then on each container has logs, including a crash-looping one's last run.
# Waiting for Ready instead would block on an unready pod whose logs system logs
# reads fine. Pods still Pending at the deadline are not a failure here: the
# test then runs and reports whatever system logs does. A failed kubectl call
# never counts as "nothing is Pending"; if the last call before the deadline
# failed, the helper returns non-zero.
wait_for_meshery_pods_started() {
    command -v kubectl >/dev/null 2>&1 || return 0
    local deadline=$((SECONDS + 180)) pending listed
    while true; do
        listed=false
        if pending="$(kubectl -n meshery get pods --field-selector=status.phase=Pending -o name)"; then
            listed=true
            if [[ -z "$pending" ]]; then
                return 0
            fi
        fi
        if ((SECONDS >= deadline)); then
            [[ "$listed" == true ]] && return 0
            return 1
        fi
        sleep 5
    done
}

# Prints the names of all pods in the meshery namespace, one per line.
meshery_namespace_pods() {
    kubectl -n meshery get pods -o go-template='{{range .items}}{{.metadata.name}}{{"\n"}}{{end}}'
}

# Prints, sorted, the pods in the meshery namespace that have log output in at
# least one container. Logs only grow, so each of these must be a source of a
# later system logs run; a container that has written nothing yet produces no
# log line, so it is not expected. A container that has never started has no
# logs either: kubelet answers "is waiting to start" for exactly that case,
# which counts as no logs. Any other kubectl error fails.
pods_with_logs() {
    local pods pod containers container found=""
    local first_byte="$BATS_TEST_TMPDIR/first-log-byte" log_error="$BATS_TEST_TMPDIR/log-error"
    pods="$(meshery_namespace_pods)" || return 1
    for pod in $pods; do
        containers="$(kubectl -n meshery get pod "$pod" -o jsonpath='{.spec.containers[*].name}')" || return 1
        for container in $containers; do
            if ! kubectl -n meshery logs "$pod" -c "$container" --limit-bytes=1 >"$first_byte" 2>"$log_error"; then
                if grep -q 'is waiting to start' "$log_error"; then
                    continue
                fi
                cat "$log_error" >&2
                return 1
            fi
            if [[ -s "$first_byte" ]]; then
                found+="$pod"$'\n'
                break
            fi
        done
    done
    printf '%s' "$found" | sort -u
}

# Prints, sorted, the pods a Deployment selects with its own label selector.
# This identifies a component's pods independently of how system logs matches
# component names. Only matchLabels selectors are supported: an empty selector
# would match every pod in the namespace, and ignoring matchExpressions would
# widen the set, so either one fails instead.
deployment_pods() {
    local selector expressions pods
    selector="$(kubectl -n meshery get deployment "$1" \
        -o go-template='{{range $k, $v := .spec.selector.matchLabels}}{{$k}}={{$v}},{{end}}')" || return 1
    expressions="$(kubectl -n meshery get deployment "$1" -o jsonpath='{.spec.selector.matchExpressions}')" || return 1
    if [[ -z "$selector" || -n "$expressions" ]]; then
        echo "deployment/$1 must select its pods with matchLabels only (matchLabels: \"${selector%,}\", matchExpressions: \"$expressions\")" >&2
        return 1
    fi
    pods="$(kubectl -n meshery get pods -l "${selector%,}" \
        -o go-template='{{range .items}}{{.metadata.name}}{{"\n"}}{{end}}')" || return 1
    sort -u <<<"$pods"
}

# Prints, sorted, the pods in the meshery namespace whose names contain $1.
namespace_pods_matching() {
    local pods
    pods="$(meshery_namespace_pods)" || return 1
    grep -F -- "$1" <<<"$pods" | sort -u
}

# Prints, sorted, the distinct pods that the log lines in $output came from.
# On Kubernetes, system logs writes each line as
# "<pod>/<container><TAB>|<TAB><message>".
log_source_pods() {
    printf '%s\n' "$output" | awk -F'\t' '$2 == "|" { split($1, source, "/"); print source[1] }' | sort -u
}

@test "[cut=System][tg=System Management] mesheryctl system logs prints Meshery logs" {
    local check_pods=false server_pod expected_pods
    if [[ "$PLATFORM_UNDER_TEST" == "kubernetes" ]] && command -v kubectl >/dev/null 2>&1; then
        check_pods=true
        server_pod="$(deployment_pods meshery)"
        # Read before system logs runs, so every pod listed already has logs.
        expected_pods="$(pods_with_logs)" || fail "kubectl could not read the logs of the pods in the meshery namespace"
        if [[ "$(grep -c . <<<"$expected_pods")" -lt 2 ]]; then
            fail "precondition: expected at least two pods with logs in the meshery namespace, found:"$'\n'"$expected_pods"
        fi
    fi

    run "$MESHERYCTL_BIN" system logs
    assert_success

    assert_output --partial "Starting Meshery logging..."

    if [[ "$check_pods" == true ]]; then
        local sources missing
        sources="$(log_source_pods)"
        if ! grep -qxF -- "$server_pod" <<<"$sources"; then
            fail "expected log lines from the Meshery server pod $server_pod, got sources:"$'\n'"$sources"
        fi
        # With no component named, system logs reads every pod in the namespace.
        missing="$(comm -23 <(printf '%s\n' "$expected_pods") <(printf '%s\n' "$sources"))"
        if [[ -n "$missing" ]]; then
            fail "expected log lines from every pod with logs; missing:"$'\n'"$missing"$'\n'"got sources:"$'\n'"$sources"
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

    local expected
    expected="$(deployment_pods meshery)"

    # timeout exits with 124 only if the command was still running when the time ran out.
    run timeout --kill-after=5 20 "$MESHERYCTL_BIN" system logs meshery --follow
    assert_equal "$status" 124

    assert_equal "$(log_source_pods)" "$expected"
}

@test "[cut=System][tg=System Management] mesheryctl system logs rejects a nonexistent component" {
    skip_unless_kubernetes

    local existing
    existing="$(namespace_pods_matching not-a-meshery-component)"
    if [[ -n "$existing" ]]; then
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
