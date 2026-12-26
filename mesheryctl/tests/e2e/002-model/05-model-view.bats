#!/usr/bin/env bats

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries
  MESHERYCTL_DIR=$(dirname "$MESHERYCTL_BIN")
  REQUIRED_FIELDS='
    .id != null and
    .schemaVersion != null and
    .displayName != null and
    .status != null and
    .subCategory != null and
    .model != null and
    .name != null and
    .version != null and
    .registrant.id != null and
    .category.id != null and
    .relationships_count != null and
    .components_count != null and
    has(\"components\") and
    has(\"relationships\")
    '
  export TESTDATA_DIR="$MESHERYCTL_DIR/tests/e2e/002-model/testdata/model-view"
}

@test "[cut=Model][tg=Model View] mesheryctl model view rejects missing or extra model arguments" {
  run "$MESHERYCTL_BIN" model view

  assert_failure
  assert_output --partial "only one argument must be provided"

  run "$MESHERYCTL_BIN" model view first second

  assert_failure
  assert_output --partial "only one argument must be provided"
}

@test "[cut=Model][tg=Model View] mesheryctl model view displays an existing model" {
  run bash -c "printf '\n' | $MESHERYCTL_BIN model view amd-gpu -o json \
    | yq -e \"$REQUIRED_FIELDS\""

  assert_success
  assert_output "true"
}

@test "[cut=Model][tg=Model View] mesheryctl model view handles non-existent models gracefully" {
  run $MESHERYCTL_BIN model view non-existent-model

  assert_success
  assert_output --partial "No model(s) found for the given name  non-existent-model"
}

@test "[cut=Model][tg=Model View] mesheryctl model view rejects an unsupported output format" {
  run "$MESHERYCTL_BIN" model view non-existent-model --output-format xml

  assert_failure
  assert_output --partial "Invalid value for --output-format 'xml'"
  assert_output --partial "valid values are json yaml"
}

@test "[cut=Model][tg=Model View] mesheryctl model view supports JSON output" {
  run bash -c "printf '\n' | $MESHERYCTL_BIN model view amd-gpu -o json \
    | jq -e \"$REQUIRED_FIELDS\""

  assert_success
  assert_output "true"
}

@test "[cut=Model][tg=Model View] mesheryctl model view supports YAML output" {
  run bash -c "printf '\n' | $MESHERYCTL_BIN model view amd-gpu -o yaml \
    | yq -e \"$REQUIRED_FIELDS\""

  assert_success
  assert_output "true"
}

@test "[cut=Model][tg=Model View] mesheryctl model view --save writes the model JSON to a file" {
  # model view --save writes under $HOME/.meshery, so run it against a
  # per-test home carrying the suite's config and auth file, then assert on
  # the written file instead of the "Data saved to file" console line.
  local save_home="$BATS_TEST_TMPDIR/home"
  # os.UserHomeDir() reads $HOME on Unix but %USERPROFILE% on Windows, so a
  # native mesheryctl under Git Bash ignores HOME unless USERPROFILE is
  # redirected too - and it needs a native path, not the POSIX one.
  local save_home_win="$save_home"
  if command -v cygpath >/dev/null 2>&1; then
    save_home_win="$(cygpath -w "$save_home")"
  fi
  mkdir -p "$save_home/.meshery"
  run cp "$MESHERY_CONFIG_FILE_PATH" "$MESHERY_AUTH_FILE" "$save_home/.meshery/"
  assert_success

  run bash -c 'printf "\n" | HOME="$1" USERPROFILE="$2" "$3" model view amd-gpu -o json --save' _ "$save_home" "$save_home_win" "$MESHERYCTL_BIN"
  assert_success

  shopt -s nullglob
  local saved=("$save_home"/.meshery/model_*.json)
  assert_equal "${#saved[@]}" 1
  assert_file_exist "${saved[0]}"

  run jq -e '.name == "amd-gpu"' "${saved[0]}"
  assert_success
  assert_output "true"
}
