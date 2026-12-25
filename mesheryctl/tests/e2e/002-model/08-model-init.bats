#!/usr/bin/env bats

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries

  # model init is offline: every scaffold is written to a per-test temp dir
  export MODEL_INIT_DIR="$BATS_TEST_TMPDIR"
}

@test "[cut=Model][tg=Model Init] given a model name when running mesheryctl model init then the scaffold is created with the default version and json format" {
  run $MESHERYCTL_BIN model init init-default-model --path "$MODEL_INIT_DIR"
  assert_success

  assert_output --partial "Creating new Meshery model: init-default-model"
  assert_output --partial "Created init-default-model model at"

  assert_dir_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/components"
  assert_dir_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/relationships"
  assert_dir_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/connections"
  assert_dir_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/credentials"
  assert_file_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/model.json"
  assert_file_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/components/component.json"
  assert_file_exists "$MODEL_INIT_DIR/init-default-model/v0.1.0/relationships/relationship.json"
}

@test "[cut=Model][tg=Model Init] given a --version flag when running mesheryctl model init then the scaffold is created under that version folder" {
  run $MESHERYCTL_BIN model init init-version-model --path "$MODEL_INIT_DIR" --version v1.2.3
  assert_success

  assert_file_exists "$MODEL_INIT_DIR/init-version-model/v1.2.3/model.json"
  assert_file_exists "$MODEL_INIT_DIR/init-version-model/v1.2.3/components/component.json"
  assert_file_exists "$MODEL_INIT_DIR/init-version-model/v1.2.3/relationships/relationship.json"
  assert_dir_not_exists "$MODEL_INIT_DIR/init-version-model/v0.1.0"
}

@test "[cut=Model][tg=Model Init] given a --path to a directory that does not exist when running mesheryctl model init then the scaffold is created under that path" {
  run $MESHERYCTL_BIN model init init-path-model --path "$MODEL_INIT_DIR/nested/target"
  assert_success

  assert_output --partial "Created init-path-model model at $MODEL_INIT_DIR/nested/target/init-path-model"
  assert_file_exists "$MODEL_INIT_DIR/nested/target/init-path-model/v0.1.0/model.json"
}

@test "[cut=Model][tg=Model Init] given --output-format yaml when running mesheryctl model init then the scaffold files are yaml" {
  run $MESHERYCTL_BIN model init init-yaml-model --path "$MODEL_INIT_DIR" --output-format yaml
  assert_success

  assert_file_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/model.yaml"
  assert_file_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/components/component.yaml"
  assert_file_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/relationships/relationship.yaml"
  assert_file_not_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/model.json"
  assert_file_not_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/components/component.json"
  assert_file_not_exists "$MODEL_INIT_DIR/init-yaml-model/v0.1.0/relationships/relationship.json"
}

@test "[cut=Model][tg=Model Init] given no model name when running mesheryctl model init then an invalid argument error is displayed" {
  run $MESHERYCTL_BIN model init --path "$MODEL_INIT_DIR"
  assert_failure

  assert_output --partial "model init requires one argument: 'Model name' using kebab-cased (eg. model-name, aws-model-name)"
}

@test "[cut=Model][tg=Model Init] given more than one model name when running mesheryctl model init then an invalid argument error is displayed" {
  run $MESHERYCTL_BIN model init init-first-model init-second-model --path "$MODEL_INIT_DIR"
  assert_failure

  assert_output --partial "model init requires one argument: 'Model name' using kebab-cased (eg. model-name, aws-model-name)"
  assert_dir_not_exists "$MODEL_INIT_DIR/init-first-model"
  assert_dir_not_exists "$MODEL_INIT_DIR/init-second-model"
}

@test "[cut=Model][tg=Model Init] given an invalid model name when running mesheryctl model init then an error message is displayed" {
  run $MESHERYCTL_BIN model init Init_Invalid_Model --path "$MODEL_INIT_DIR"
  assert_failure

  assert_output --partial "invalid model name: name must match pattern ^[a-z0-9-]+$"
  assert_dir_not_exists "$MODEL_INIT_DIR/Init_Invalid_Model"
}

@test "[cut=Model][tg=Model Init] given an existing model version folder when running mesheryctl model init then a folder exists error is displayed" {
  run $MESHERYCTL_BIN model init init-existing-model --path "$MODEL_INIT_DIR"
  assert_success
  cp "$MODEL_INIT_DIR/init-existing-model/v0.1.0/model.json" "$MODEL_INIT_DIR/model.json.before"

  run $MESHERYCTL_BIN model init init-existing-model --path "$MODEL_INIT_DIR"
  assert_failure

  assert_output --partial "init-existing-model/v0.1.0 exists, please specify different model name or version"
  assert_files_equal "$MODEL_INIT_DIR/model.json.before" "$MODEL_INIT_DIR/init-existing-model/v0.1.0/model.json"
}

@test "[cut=Model][tg=Model Init] given an invalid --version when running mesheryctl model init then an invalid flag error is displayed" {
  run $MESHERYCTL_BIN model init init-bad-version-model --path "$MODEL_INIT_DIR" --version 1.2
  assert_failure

  assert_output --partial "Invalid value for --version '1.2': version must be in format vX.X.X"
  assert_dir_not_exists "$MODEL_INIT_DIR/init-bad-version-model"
}

@test "[cut=Model][tg=Model Init] given an invalid --output-format when running mesheryctl model init then an invalid flag error is displayed" {
  run $MESHERYCTL_BIN model init init-bad-format-model --path "$MODEL_INIT_DIR" --output-format protobuf
  assert_failure

  assert_output --partial "Invalid value for --output-format 'protobuf': valid values are json yaml"
  assert_dir_not_exists "$MODEL_INIT_DIR/init-bad-format-model"
}
