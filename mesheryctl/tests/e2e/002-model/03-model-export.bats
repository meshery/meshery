#!/usr/bin/env bats

setup() {
   load "$E2E_HELPERS_PATH/bats_libraries"
	_load_bats_libraries

  export TESTDATA_DIR="$TEMP_DATA_DIR/testdata/model"
  mkdir -p "$TESTDATA_DIR"

  export FIXTURES_DIR="$BATS_TEST_DIRNAME/fixtures"
}



@test "[cut=Model][tg=Model Export] mesheryctl model export displays usage instructions when no model name provided" {
  run $MESHERYCTL_BIN model export
  assert_failure
  
  assert_output --partial "Please provide a model name or --model-id."
  assert_output --partial "Usage: mesheryctl model export [model-name | --model-id <model-id>]"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export succeeds with default options" {
  run $MESHERYCTL_BIN model export accurate -l "$TESTDATA_DIR"
  assert_success

  assert_output --partial "Exported model to $TESTDATA_DIR"
  assert_file_exists "$TESTDATA_DIR/accurate.tar"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export succeeds with tar output type" {
  run $MESHERYCTL_BIN model export accurate -l $TESTDATA_DIR -o tar
  assert_success

  assert_output --partial "Exported model to $TESTDATA_DIR"
  
  assert_file_exists "$TESTDATA_DIR/accurate.tar.gz"

}

@test "[cut=Model][tg=Model Export] mesheryctl model export succeeds with json output format" {
  run $MESHERYCTL_BIN model export accurate -t json -l $TESTDATA_DIR
  assert_success

  assert_output --partial "Exported model to $TESTDATA_DIR"
  assert_file_exists "$TESTDATA_DIR/accurate.tar"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export includes version when specified" {
  run $MESHERYCTL_BIN model export accurate --version v2.1.0 -l $TESTDATA_DIR
  assert_success

  assert_output --partial "Exported model to $TESTDATA_DIR"
  assert_file_exists "$TESTDATA_DIR/accurate-v2.1.0.tar"
}

@test "[cut=Model][tg=Model Export] mesheryctl exports the exact unprefixed meshery-core version" {
  # A fresh registry seeds meshery-core 0.7.2. Keep this shared-registry check read-only.
  local version=0.7.2
  run "$MESHERYCTL_BIN" model export meshery-core --version "$version" -o tar -t json -l "$BATS_TEST_TMPDIR" --discard-components --discard-relationships
  assert_success
  run tar -xOzf "$BATS_TEST_TMPDIR/meshery-core-0.7.2.tar.gz" "$version/v1.0.0/model.json"
  assert_success
  run jq -r '.model.version' <<< "$output"
  assert_success
  assert_output "$version"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export handles discard flags correctly" {
  run "$MESHERYCTL_BIN" model export accurate --discard-components --discard-relationships -l "$BATS_TEST_TMPDIR"
  assert_success

  assert_output --partial "Exported model to $BATS_TEST_TMPDIR"
  assert_file_exists "$BATS_TEST_TMPDIR/accurate.tar"

}

# Fails if a rejected export left anything in the output directory: a CLI that
# wrote an export and then reported the validation error would otherwise pass.
assert_no_export_artifacts() {
  local dir="$1" artifacts
  artifacts="$(find "$dir" -mindepth 1 -print)"
  if [[ -n "$artifacts" ]]; then
    fail "expected no export artifacts in $dir, found:"$'\n'"$artifacts"
  fi
}

@test "[cut=Model][tg=Model Export] mesheryctl model export rejects an unsupported output format" {
  local export_dir="$BATS_TEST_TMPDIR/export"
  mkdir -p "$export_dir"

  run "$MESHERYCTL_BIN" model export accurate -t xml -l "$export_dir"
  assert_failure

  assert_output --partial "Invalid value for --output-format 'xml': valid values are json yaml"
  refute_output --partial "Exported model to"
  assert_no_export_artifacts "$export_dir"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export rejects an unsupported output type" {
  local export_dir="$BATS_TEST_TMPDIR/export"
  mkdir -p "$export_dir"

  run "$MESHERYCTL_BIN" model export accurate -o invalid -l "$export_dir"
  assert_failure

  assert_output --partial "Invalid value for --output-type 'invalid': valid values are oci tar"
  refute_output --partial "Exported model to"
  assert_no_export_artifacts "$export_dir"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export rejects a registry version that is not semver" {
  local export_dir="$BATS_TEST_TMPDIR/export"
  mkdir -p "$export_dir"

  run "$MESHERYCTL_BIN" model export accurate --version not-a-semver -l "$export_dir"
  assert_failure

  assert_output --partial "Invalid value for --version 'not-a-semver': version must be in format X.X.X or vX.X.X"
  refute_output --partial "Exported model to"
  assert_no_export_artifacts "$export_dir"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export rejects a nonexistent output directory" {
  # No trailing slash: the dirpath validator accepts a missing path that ends with "/".
  local missing_dir="$BATS_TEST_TMPDIR/does-not-exist"
  run "$MESHERYCTL_BIN" model export accurate -l "$missing_dir"
  assert_failure

  assert_output --partial "Invalid value for --output-location '$missing_dir': directory does not exist"
  refute_output --partial "Exported model to"
  # Nothing at all may be created at the path, neither a directory nor a file.
  if [[ -e "$missing_dir" ]]; then
    fail "expected nothing at $missing_dir after a rejected export"
  fi
}

@test "[cut=Model][tg=Model Export] mesheryctl model export rejects extra positional arguments" {
  local export_dir="$BATS_TEST_TMPDIR/export"
  mkdir -p "$export_dir"

  run "$MESHERYCTL_BIN" model export accurate extra-arg -l "$export_dir"
  assert_failure

  assert_output --partial "too many arguments specified"
  assert_output --partial "Usage: mesheryctl model export [model-name | --model-id <model-id>]"
  refute_output --partial "Exported model to"
  assert_no_export_artifacts "$export_dir"
}

@test "[cut=Model][tg=Model Export] mesheryctl model export fails when model does not exist" {
  local export_dir="$BATS_TEST_TMPDIR/nonexistent-export"
  mkdir -p "$export_dir"

  run "$MESHERYCTL_BIN" model export nonexistent-model -l "$export_dir"
  assert_failure

  assert_output --partial "model with name nonexistent-model has not been found"
  assert_no_export_artifacts "$export_dir"
}
