#!/usr/bin/env bats

# Import the fixture model so the registry holds at least one relationship,
# whatever the server was seeded with.
setup_file() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries

  run $MESHERYCTL_BIN model import -f "$BATS_TEST_DIRNAME/fixtures/relationship-model/valid-model"
  assert_success
}

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries

  load "$E2E_HELPERS_PATH/constants"

  UUID_ROW_REGEX='^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[[:space:]]'
}

@test "[cut=Relationship][tg=Relationship List] given --help flag when running mesheryctl relationship list --help then command usage is displayed" {
  run $MESHERYCTL_BIN relationship list --help

  assert_success
  assert_output --partial "List all relationships registered in Meshery Server"
}

@test "[cut=Relationship][tg=Relationship List] given --count flag when running mesheryctl relationship list --count then the total number of relationships is displayed" {
  run $MESHERYCTL_BIN relationship list --count

  assert_success
  assert_output --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
}

@test "[cut=Relationship][tg=Relationship List] given --page flag when running mesheryctl relationship list --page 1 then a table with header and pagination info is displayed" {
  run $MESHERYCTL_BIN relationship list --page 1

  assert_success
  assert_line --index 0 --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
  assert_line --index 1 --partial "Page: 1"
  assert_line --index 2 --partial "ID"
  assert_line --index 2 --partial "MODEL NAME"
  assert_line --index 3 --regexp "$UUID_ROW_REGEX"
}

@test "[cut=Relationship][tg=Relationship List] given --pagesize flag when running mesheryctl relationship list --page 1 --pagesize 2 then no more than two relationships are displayed" {
  run $MESHERYCTL_BIN relationship list --count
  assert_success
  assert_output --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
  local total
  total=$(echo "$output" | grep -oE '[0-9]+$' | tail -n 1)
  # setup_file imported the fixture, so there is at least one relationship.
  assert [ "$total" -ge 1 ]
  local expected_rows=$(( total < 2 ? total : 2 ))

  run $MESHERYCTL_BIN relationship list --page 1 --pagesize 2

  assert_success
  assert_equal "$(echo "$output" | grep -cE "$UUID_ROW_REGEX")" "$expected_rows"
}

@test "[cut=Relationship][tg=Relationship List] given an extra argument when running mesheryctl relationship list extra-arg then an error message is displayed" {
  run $MESHERYCTL_BIN relationship list extra-arg

  assert_failure
  assert_output --partial "too many arguments specified"
  assert_output --partial "Usage: mesheryctl relationship list"
}

@test "[cut=Relationship][tg=Relationship List] given an invalid page number when running mesheryctl relationship list --page 0 then an error message is displayed" {
  run $MESHERYCTL_BIN relationship list --page 0

  assert_failure
  assert_output --partial "Invalid value for --page '0'"
}

@test "[cut=Relationship][tg=Relationship List] given an invalid page size when running mesheryctl relationship list --pagesize 0 then an error message is displayed" {
  run $MESHERYCTL_BIN relationship list --pagesize 0

  assert_failure
  assert_output --partial "Invalid value for --pagesize '0'"
}
