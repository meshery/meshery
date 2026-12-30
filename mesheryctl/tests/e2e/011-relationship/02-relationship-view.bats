#!/usr/bin/env bats

# The fixture model has exactly one relationship, so `relationship view` resolves
# it without the interactive selection prompt (BATS runs without a terminal).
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

  REQUIRED_FIELDS='
    .id != null and
    .kind == "edge" and
    .type == "non-binding" and
    .subType == "reference" and
    .schemaVersion != null and
    .model.name == "'"$FIXTURE_MODEL_NAME"'" and
    (.selectors | length) > 0
  '
}

teardown() {
  if [[ -n "${FILE_TO_CLEANUP:-}" && -f "$FILE_TO_CLEANUP" ]]; then
    rm -f "$FILE_TO_CLEANUP"
  fi
  FILE_TO_CLEANUP=""
}

assert_invalid_view_args() {
  assert_failure
  assert_output --partial "only one argument must be provided"
  assert_output --partial "Invalid Argument"
}

test_view_format() {
  local format=$1 validator=$2

  run bash -o pipefail -c "printf '\n' | $MESHERYCTL_BIN relationship view $FIXTURE_MODEL_NAME -o $format \
    | $validator -e '$REQUIRED_FIELDS'"

  assert_success
  assert_output "true"
}

test_view_save() {
  local format=$1 validator=$2

  run bash -c "printf '\n' | $MESHERYCTL_BIN relationship view $FIXTURE_MODEL_NAME -o $format --save"

  assert_success
  assert_output --partial "Data saved to file:"
  FILE_TO_CLEANUP="$(echo "$output" | sed -n 's/.*Data saved to file: //p')"
  assert_file_exist "$FILE_TO_CLEANUP"

  run $validator -e "$REQUIRED_FIELDS" "$FILE_TO_CLEANUP"
  assert_success
  assert_output "true"
}

@test "[cut=Relationship][tg=Relationship View] given no model name when running mesheryctl relationship view then an error message is displayed" {
  run $MESHERYCTL_BIN relationship view

  assert_invalid_view_args
}

@test "[cut=Relationship][tg=Relationship View] given more than one model name when running mesheryctl relationship view model1 model2 then an error message is displayed" {
  run $MESHERYCTL_BIN relationship view model1 model2

  assert_invalid_view_args
}

@test "[cut=Relationship][tg=Relationship View] given a non-existent model when running mesheryctl relationship view non-existent-model then a not found error is displayed" {
  run $MESHERYCTL_BIN relationship view non-existent-model

  assert_failure
  assert_output --partial "No relationship(s) found for the model with name: non-existent-model"
}

@test "[cut=Relationship][tg=Relationship View] given an invalid output format when running mesheryctl relationship view model-name -o xml then an error message is displayed" {
  run $MESHERYCTL_BIN relationship view "$FIXTURE_MODEL_NAME" -o xml

  assert_failure
  assert_output --partial 'Provided output format "xml" is invalid'
}

@test "[cut=Relationship][tg=Relationship View] given a model with one relationship when running mesheryctl relationship view model-name then the relationship is displayed in yaml by default" {
  run bash -o pipefail -c "printf '\n' | $MESHERYCTL_BIN relationship view $FIXTURE_MODEL_NAME \
    | yq -e '$REQUIRED_FIELDS'"

  assert_success
  assert_output "true"
}

@test "[cut=Relationship][tg=Relationship View] given a valid format when running mesheryctl relationship view model-name -o json then the relationship is displayed in json" {
  test_view_format "json" "jq"
}

@test "[cut=Relationship][tg=Relationship View] given a valid format when running mesheryctl relationship view model-name -o yaml then the relationship is displayed in yaml" {
  test_view_format "yaml" "yq"
}

@test "[cut=Relationship][tg=Relationship View] given --save flag when running mesheryctl relationship view model-name -o json --save then the relationship is saved to a json file" {
  test_view_save "json" "jq"
}

@test "[cut=Relationship][tg=Relationship View] given --save flag when running mesheryctl relationship view model-name -o yaml --save then the relationship is saved to a yaml file" {
  test_view_save "yaml" "yq"
}
