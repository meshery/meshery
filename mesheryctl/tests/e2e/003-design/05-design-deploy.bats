#!/usr/bin/env bats

setup() {
  load "$E2E_HELPERS_PATH/bats_libraries"
  _load_bats_libraries
  load "$E2E_HELPERS_PATH/meshery_api"
  meshery_api_env

  export TESTDATA_DIR="$TEMP_DATA_DIR/testdata/design"
  mkdir -p "$TESTDATA_DIR"

  export FIXTURES_DIR="$BATS_TEST_DIRNAME/fixtures"
  export SHARED_FIXTURES_DIR="$BATS_TEST_DIRNAME/fixtures/design-import"
}

@test "given --file and --source flags provided when mesheryctl design deploy --file file-path --source source-type then design is deployed" {
  run $MESHERYCTL_BIN design deploy -f "$SHARED_FIXTURES_DIR/nginx.yaml" -s "Kubernetes Manifest" --contexts "$(_this_servers_connection_id)"

  assert_success
  assert_output --partial "design deployed"
}

@test "given an invalid file path when mesheryctl design deploy --file invalid-file-path --source source-type then an error message is displayed" {
  run $MESHERYCTL_BIN design deploy -f "$TESTDATA_DIR/nonexistent.yaml" -s "Kubernetes Manifest"

  assert_failure
  assert_output --partial "Invalid value for --file '$TESTDATA_DIR/nonexistent.yaml'"
}

@test "given an ignored source type when mesheryctl design deploy --file file-path --source invalid-source-type then design is deployed with a deprecation message" {
  run $MESHERYCTL_BIN design deploy -f "$SHARED_FIXTURES_DIR/nginx.yaml" -s "InvalidSourceType" --contexts "$(_this_servers_connection_id)"

  assert_success
  assert_output --partial "Flag --source-type has been deprecated"
}

@test "given no required flags when mesheryctl design deploy then an appropriate error is displayed" {
  run $MESHERYCTL_BIN design deploy

  assert_failure
  assert_output --partial "Unable to deploy design"
}

@test "given no --contexts flag when mesheryctl design deploy --file then the clusters to target are listed" {
  run $MESHERYCTL_BIN design deploy -f "$SHARED_FIXTURES_DIR/nginx.yaml"

  assert_failure
  assert_output --partial "--contexts"
}
