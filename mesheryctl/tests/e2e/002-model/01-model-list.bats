#!/usr/bin/env bats

setup() {
   load "$E2E_HELPERS_PATH/bats_libraries"
	_load_bats_libraries

  load "$E2E_HELPERS_PATH/constants"

}

@test "[cut=Model][tg=Model List] mesheryctl model list --help displays usage" {
  run $MESHERYCTL_BIN model list --help
  assert_success

  assert_output --partial "List all registered models by pagination"
  assert_output --partial "mesheryctl model list [flags]"
}

@test "[cut=Model][tg=Model List] mesheryctl model list without flags displays the first page of models" {
  run $MESHERYCTL_BIN model list
  assert_success

  assert_line --index 0 --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
  assert_line --index 1 "Page: 1"
  assert_line --index 2 --regexp "^ID[[:space:]]+MODEL[[:space:]]+CATEGORY[[:space:]]+VERSION"
}

@test "[cut=Model][tg=Model List] mesheryctl model list --page 1 --pagesize 2 displays two models" {
  run $MESHERYCTL_BIN model list --page 1 --pagesize 2
  assert_success

  # Total, page number and header, then one row per model, each starting with its ID.
  assert_equal "${#lines[@]}" 5
  assert_line --index 1 "Page: 1"
  assert_line --index 3 --regexp "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]"
  assert_line --index 4 --regexp "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]"
}

@test "[cut=Model][tg=Model List] mesheryctl model list with an argument displays an error" {
  run $MESHERYCTL_BIN model list foo
  assert_failure

  assert_output --partial "this command takes no arguments"
}

@test "[cut=Model][tg=Model List] mesheryctl model list --page 0 displays an invalid flag error" {
  run $MESHERYCTL_BIN model list --page 0
  assert_failure

  assert_output --partial "Invalid value for --page '0'"
}

@test "[cut=Model][tg=Model List] mesheryctl model list --pagesize 0 displays an invalid flag error" {
  run $MESHERYCTL_BIN model list --pagesize 0
  assert_failure

  assert_output --partial "Invalid value for --pagesize '0'"
}

@test "[cut=Model][tg=Model List] mesheryctl model list --page 1 return total numbers of models" {
  run $MESHERYCTL_BIN model list --page 1
  assert_success

  assert_line --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
}

@test "[cut=Model][tg=Model List] mesheryctl model list --count return total numbers of models" {
  run $MESHERYCTL_BIN model list --count
  assert_success

  assert_output --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
}
