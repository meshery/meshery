#!/usr/bin/env bats

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries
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
  run $MESHERYCTL_BIN model search "  accurate  "
  assert_success

  assert_output --partial "accurate"
  assert_output --partial "MODEL"
}

@test "[cut=Model][tg=Model Search] mesheryctl model search limits the first page to two results" {
  run $MESHERYCTL_BIN model search a --page 1 --pagesize 2
  assert_success

  assert_equal "${#lines[@]}" 5
  assert_line --index 1 "Page: 1"
  assert_line --index 2 --regexp "^ID[[:space:]]+MODEL[[:space:]]+CATEGORY[[:space:]]+VERSION"
  assert_line --index 3 --regexp "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]"
  assert_line --index 4 --regexp "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]"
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
