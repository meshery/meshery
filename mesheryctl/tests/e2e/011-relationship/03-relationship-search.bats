#!/usr/bin/env bats

# Searches are scoped to the fixture model, so the expected results do not
# depend on which models the server's registry happens to contain.
FIXTURE_MODEL_NAME="model_cli-e2e-relationship"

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

@test "[cut=Relationship][tg=Relationship Search] given no search flags when running mesheryctl relationship search then an error message is displayed" {
  run $MESHERYCTL_BIN relationship search

  assert_failure
  assert_output --partial "at least one of [--kind, --subtype, --type, --model] is required"
  assert_output --partial "Usage: mesheryctl relationship search"
}

@test "[cut=Relationship][tg=Relationship Search] given a positional argument when running mesheryctl relationship search extra-arg --kind edge then an error message is displayed" {
  run $MESHERYCTL_BIN relationship search extra-arg --kind edge

  assert_failure
  assert_output --partial "too many arguments specified"
  assert_output --partial "Usage: mesheryctl relationship search"
}

@test "[cut=Relationship][tg=Relationship Search] given an invalid page number when running mesheryctl relationship search --kind edge --page 0 then an error message is displayed" {
  run $MESHERYCTL_BIN relationship search --kind edge --page 0

  assert_failure
  assert_output --partial "Invalid value for --page '0'"
}

@test "[cut=Relationship][tg=Relationship Search] given --model flag when running mesheryctl relationship search --model model-name then the relationships of that model are displayed" {
  run $MESHERYCTL_BIN relationship search --model "$FIXTURE_MODEL_NAME"

  assert_success
  assert_line --index 0 "Total number of relationships: 1"
  assert_output --partial "$FIXTURE_MODEL_NAME"
  assert_output --partial "edge"
  assert_output --partial "reference"
  assert_output --partial "non-binding"
}

@test "[cut=Relationship][tg=Relationship Search] given --kind, --type, --subtype and --model flags when running mesheryctl relationship search then only matching relationships are displayed" {
  run $MESHERYCTL_BIN relationship search --kind edge --type non-binding --subtype reference --model "$FIXTURE_MODEL_NAME"

  assert_success
  assert_line --index 0 "Total number of relationships: 1"
  assert_output --partial "$FIXTURE_MODEL_NAME"
}

@test "[cut=Relationship][tg=Relationship Search] given --page flag when running mesheryctl relationship search --model model-name --page 1 then a table with header and pagination info is displayed" {
  run $MESHERYCTL_BIN relationship search --model "$FIXTURE_MODEL_NAME" --page 1

  assert_success
  assert_line --index 0 --regexp "$LIST_COMMAND_OUTPUT_REGEX_PATTERN"
  assert_line --index 1 --partial "Page: 1"
  assert_line --index 2 --partial "MODEL NAME"
}

@test "[cut=Relationship][tg=Relationship Search] given a kind that matches nothing when running mesheryctl relationship search --kind non-existent-kind then no relationships are found" {
  run $MESHERYCTL_BIN relationship search --kind non-existent-kind

  assert_success
  assert_output --partial "No relationships found"
}

@test "[cut=Relationship][tg=Relationship Search] given a model that does not exist when running mesheryctl relationship search --model non-existent-model then no relationships are found" {
  run $MESHERYCTL_BIN relationship search --model non-existent-model

  assert_success
  assert_output --partial "No relationships found"
}

@test "[cut=Relationship][tg=Relationship Search] given a subtype that does not match the model when running mesheryctl relationship search --model model-name --subtype inventory then no relationships are found" {
  run $MESHERYCTL_BIN relationship search --model "$FIXTURE_MODEL_NAME" --subtype inventory

  assert_success
  assert_output --partial "No relationships found"
}
