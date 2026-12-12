#!/usr/bin/env bats

# generate reads a local CSV and does not call Meshery Server. Every run passes
# --output into the test's temp directory: the default output path is relative
# to the working directory and points into the repository's docs data.
CSV_FIXTURES="$BATS_TEST_DIRNAME/fixtures/relationship-csv"

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries

  OUTPUT_FILE="$BATS_TEST_TMPDIR/relationships.json"
}

@test "[cut=Relationship][tg=Relationship Generate] given --help flag when running mesheryctl relationship generate --help then command usage is displayed" {
  run $MESHERYCTL_BIN relationship generate --help

  assert_success
  assert_output --partial "Generate relationships documents from a CSV file or Google Spreadsheet"
  assert_output --partial "mesheryctl relationship generate --file <path-to-relationships.csv>"
}

@test "[cut=Relationship][tg=Relationship Generate] given no source flag when running mesheryctl relationship generate then an error message is displayed" {
  run $MESHERYCTL_BIN relationship generate

  assert_failure
  assert_output --partial "at least one of the flags in the group [spreadsheet-id file] is required"
}

@test "[cut=Relationship][tg=Relationship Generate] given --spreadsheet-id without --spreadsheet-cred when running mesheryctl relationship generate then an error message is displayed" {
  run $MESHERYCTL_BIN relationship generate --spreadsheet-id test-sheet-id

  assert_failure
  assert_output --partial "if any flags in the group [spreadsheet-id spreadsheet-cred] are set they must all be set; missing [spreadsheet-cred]"
}

@test "[cut=Relationship][tg=Relationship Generate] given both --file and --spreadsheet-id when running mesheryctl relationship generate then an error message is displayed" {
  run $MESHERYCTL_BIN relationship generate --file "$CSV_FIXTURES/valid-relationships.csv" \
    --spreadsheet-id test-sheet-id --spreadsheet-cred test-cred --output "$OUTPUT_FILE"

  assert_failure
  assert_output --partial "if any flags in the group [spreadsheet-id file] are set none of the others can be"
  assert_file_not_exist "$OUTPUT_FILE"
}

@test "[cut=Relationship][tg=Relationship Generate] given a file that does not exist when running mesheryctl relationship generate --file then a file read error is displayed" {
  run $MESHERYCTL_BIN relationship generate --file "$BATS_TEST_TMPDIR/missing.csv" --output "$OUTPUT_FILE"

  assert_failure
  assert_output --partial "no such file or directory"
  assert_output --partial "File read error"
  assert_file_not_exist "$OUTPUT_FILE"
}

@test "[cut=Relationship][tg=Relationship Generate] given a CSV with only header rows when running mesheryctl relationship generate --file then an empty data error is displayed" {
  run $MESHERYCTL_BIN relationship generate --file "$CSV_FIXTURES/headers-only.csv" --output "$OUTPUT_FILE"

  assert_failure
  assert_output --partial "no relationship data found in CSV file"
  assert_file_not_exist "$OUTPUT_FILE"
}

@test "[cut=Relationship][tg=Relationship Generate] given a CSV without valid rows when running mesheryctl relationship generate --file then an error message is displayed" {
  run $MESHERYCTL_BIN relationship generate --file "$CSV_FIXTURES/no-valid-rows.csv" --output "$OUTPUT_FILE"

  assert_failure
  assert_output --partial "no valid relationship rows found in CSV file"
  assert_file_not_exist "$OUTPUT_FILE"
}

@test "[cut=Relationship][tg=Relationship Generate] given a valid CSV when running mesheryctl relationship generate --file --output then the relationships are saved as json" {
  run $MESHERYCTL_BIN relationship generate --file "$CSV_FIXTURES/valid-relationships.csv" --output "$OUTPUT_FILE"

  assert_success
  assert_output --partial "Data saved to file: $OUTPUT_FILE"
  assert_file_exist "$OUTPUT_FILE"

  # The fixture has two valid rows, plus one row without a model and one with
  # too few columns, which generate skips.
  run jq -e '
    length == 2 and
    .[0].Model == "model_cli-e2e-relationship" and
    .[0].kind == "edge" and
    .[0].type == "non-binding" and
    .[0].subType == "reference" and
    .[1].subType == "inventory"
  ' "$OUTPUT_FILE"
  assert_success
  assert_output "true"
}
