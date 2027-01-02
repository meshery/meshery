#!/usr/bin/env bash
# Run with: bash mesheryctl/tests/e2e/run_tests_local_test.sh
set -eu

suite_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
runner_dir="$fixture/mesheryctl/tests/e2e"
mkdir -p "$runner_dir/001-example" "$fixture/bin" "$fixture/home" "$fixture/caller"
cp "$suite_dir/run_tests_local.sh" "$suite_dir/setup_suite.bash" "$runner_dir/"
touch "$fixture/mesheryctl/mesheryctl" "$runner_dir/001-example/example.bats" "$fixture/caller/keep"
cat > "$fixture/bin/bats" <<'BATS'
#!/usr/bin/env bash
[[ -d "$TEMP_DATA_DIR" && "$TEMP_DATA_DIR" != "$CALLER_DIR" ]] || exit 99
touch "$TEMP_DATA_DIR/test-data"
exit "$BATS_STATUS"
BATS
chmod +x "$fixture/bin/bats"

failed=0
check_run() {
    local name=$1 expected=$2 bats_status=$3 actual=0
    shift 3
    local tmp_dir="$fixture/$name tmp"
    mkdir "$tmp_dir"
    (cd "$runner_dir" && env -u MESHERY_PROVIDER_TOKEN HOME="$fixture/home" \
        TMPDIR="$tmp_dir" TEMP_DATA_DIR="$fixture/caller" CALLER_DIR="$fixture/caller" \
        PATH="$fixture/bin:$PATH" BATS_STATUS="$bats_status" bash run_tests_local.sh "$@") \
        > "$fixture/$name.log" 2>&1 || actual=$?
    if [[ "$actual" == "$expected" && -f "$fixture/caller/keep" &&
        -z "$(find "$tmp_dir" -mindepth 1 -print -quit)" ]]; then
        echo "PASS: $name"
    else
        echo "FAIL: $name (exit=$actual, expected=$expected; leftover=$(find "$tmp_dir" -mindepth 1 -print -quit))"
        cat "$fixture/$name.log"
        failed=1
    fi
}

check_run all-success 0 0
check_run single-success 0 0 -f 001-example/example.bats
check_run single-failure 7 7 -f 001-example/example.bats
check_run invalid-file 1 99 -f nonexistent.bats
exit "$failed"
