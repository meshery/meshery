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
}

@test "[cut=Relationship][tg=Relationship] given no subcommand or flag when running mesheryctl relationship then an error message is displayed" {
  run $MESHERYCTL_BIN relationship

  assert_failure
  assert_output --partial "no command specified"
  assert_output --partial "Usage: mesheryctl relationship [subcommand]"
  assert_output --partial "Run 'mesheryctl relationship --help' to see detailed help message"
}

@test "[cut=Relationship][tg=Relationship] given --help flag when running mesheryctl relationship --help then command usage is displayed" {
  run $MESHERYCTL_BIN relationship --help

  assert_success
  assert_output --partial "Examples:"
  assert_output --partial "Available Commands:"
  assert_output --partial "list"
  assert_output --partial "search"
  assert_output --partial "view"
}

@test "[cut=Relationship][tg=Relationship] given an invalid subcommand when running mesheryctl relationship invalid-subcommand then an error message is displayed" {
  run $MESHERYCTL_BIN relationship invalid-subcommand

  assert_failure
  assert_output --partial "'invalid-subcommand' is an invalid subcommand"
  assert_output --partial "[generate, list, search, view]"
}

@test "[cut=Relationship][tg=Relationship] given --count flag when running mesheryctl relationship --count then the total number of relationships is displayed" {
  run $MESHERYCTL_BIN relationship --count

  assert_success
  assert_output --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
}
