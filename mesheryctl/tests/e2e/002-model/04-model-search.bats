#!/usr/bin/env bats

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries
}

teardown() {
  local model_name cleanup_status=0
  for model_name in "${search_fixture_models[@]}"; do
    run $MESHERYCTL_BIN model delete "$model_name"
    if [[ $status -ne 0 || ( $output != *"has been deleted"* && $output != *"No model(s) found"* ) ]]; then
      printf 'Failed to delete %s (exit %s): %s\n' "$model_name" "$status" "$output" >&2
      cleanup_status=1
    fi
  done
  return "$cleanup_status"
}

seed_search_models() {
  local source="$BATS_TEST_DIRNAME/fixtures/model-import/valid-model/0.7.2/v1.0.0"
  local count=$1 fixture_root model_name model_dir i
  fixture_root=$(mktemp -d "$BATS_TEST_TMPDIR/model-search-XXXXXXXX")
  search_query=${fixture_root##*/}
  search_query=${search_query,,}

  for ((i = 1; i <= count; i++)); do
    model_name="$search_query-$i"
    model_dir="$fixture_root/$model_name/0.7.2/v1.0.0"
    mkdir -p "$model_dir/components"
    jq --arg name "$model_name" '.name = $name | .displayName = $name' \
      "$source/model.json" > "$model_dir/model.json"
    jq --arg name "$model_name" '.model.name = $name | .model.displayName = $name' \
      "$source/components/component.json" > "$model_dir/components/component.json"

    search_fixture_models+=("$model_name")
    run $MESHERYCTL_BIN model import -f "$fixture_root/$model_name"
    assert_success
  done
}

@test "[cut=Model][tg=Model Search] mesheryctl model search displays usage instructions when no query provided" {
  run $MESHERYCTL_BIN model search
  assert_failure

  assert_output --partial "Please provide a model name."
  assert_output --partial "Usage: mesheryctl model search [query-text]"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search succeeds with default options" {
  run $MESHERYCTL_BIN model search accurate
  assert_success

  assert_output --partial "accurate"
  assert_output --partial "MODEL"
  assert_output --partial "CATEGORY"
  assert_output --partial "VERSION"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search for non-existing model" {
  run $MESHERYCTL_BIN model search random-model
  assert_success

  assert_output --partial "No models found"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search trims surrounding whitespace" {
  seed_search_models 1

  run $MESHERYCTL_BIN model search "  $search_query  "
  assert_success

  assert_line "Total number of models: 1"
  assert_output --partial "$search_query-1"
  assert_output --partial "MODEL"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search limits the first page to two results" {
  # Create more matches than fit on the first page.
  seed_search_models 3

  run $MESHERYCTL_BIN model search "$search_query" --page 1 --pagesize 2
  assert_success

  assert_line "Total number of models: 3"
  assert_line "Page: 1"
  assert_line --regexp '^ID[[:space:]]+MODEL[[:space:]]+CATEGORY[[:space:]]+VERSION'
  local uuid_row='^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]'
  assert_equal "$(printf '%s\n' "${lines[@]}" | grep -cE "$uuid_row")" 2
}

@test "[cut=Model][tg=Model Search] mesheryctl model search rejects a whitespace-only query" {
  run $MESHERYCTL_BIN model search "   "
  assert_failure

  assert_output --partial "Please provide a model name."
}

@test "[cut=Model][tg=Model Search] mesheryctl model search rejects an extra argument" {
  run $MESHERYCTL_BIN model search accurate extra
  assert_failure

  assert_output --partial "only one argument must be provided"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search rejects page zero" {
  run $MESHERYCTL_BIN model search accurate --page 0
  assert_failure

  assert_output --partial "Invalid value for --page '0'"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search rejects page size zero" {
  run $MESHERYCTL_BIN model search accurate --pagesize 0
  assert_failure

  assert_output --partial "Invalid value for --pagesize '0'"
}
