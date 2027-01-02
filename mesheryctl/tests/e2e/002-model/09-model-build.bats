#!/usr/bin/env bats

setup() {
    load "$E2E_HELPERS_PATH/bats_libraries"
    _load_bats_libraries

    MODEL_NAME="e2e-build-model"
    MODEL_VERSION="v0.1.0"

    MODEL_DIR="$BATS_TEST_TMPDIR/models"
    OUTPUT_DIR="$BATS_TEST_TMPDIR/output"
    MODEL_LAYER_ARCHIVE="$BATS_TEST_TMPDIR/model-layer.tar.gz"

    MESHERYCTL_BIN="$(cd "$(dirname "$MESHERYCTL_BIN")" && pwd)/$(basename "$MESHERYCTL_BIN")"

    mkdir -p "$MODEL_DIR" "$OUTPUT_DIR"
    cd "$OUTPUT_DIR" || return 1
}

initialize_model() {
    run $MESHERYCTL_BIN model init "$MODEL_NAME" \
        --version "$MODEL_VERSION" \
        --path "$MODEL_DIR"

    assert_success
    assert_file_exist "$MODEL_DIR/$MODEL_NAME/$MODEL_VERSION/model.json"
}

assert_no_model_archives() {
    local archive

    for archive in "$OUTPUT_DIR"/*.tar; do
        if [ -f "$archive" ]; then
            printf 'Unexpected model archive: %s\n' "$archive" >&2
            return 1
        fi
    done
}

assert_model_archive() {
    local archive="$1"
    local layer_archive="$2"
    local manifest
    local config
    local layer
    local model_member

    assert_file_exist "$archive"
    [ -s "$archive" ]

    run tar -tf "$archive"
    assert_success
    assert_line "manifest.json"

    manifest="$(tar -xOf "$archive" manifest.json)"

    run jq -e --arg tag "$MODEL_NAME:latest" \
        'length == 1 and
         (.[0].RepoTags | index($tag) != null) and
         (.[0].Config | type == "string" and length > 0) and
         (.[0].Layers | type == "array" and length == 1)' \
        <<< "$manifest"

    assert_success

    config="$(jq -er '.[0].Config' <<< "$manifest")"
    layer="$(jq -er '.[0].Layers[0]' <<< "$manifest")"

    run tar -tf "$archive"
    assert_success
    assert_line "$config"
    assert_line "$layer"

    run tar -xOf "$archive" "$config"
    assert_success

    run jq -e 'type == "object"' <<< "$output"
    assert_success

    tar -xOf "$archive" "$layer" > "$layer_archive"

    run tar -tzf "$layer_archive"
    assert_success

    run grep -E '(^|/)model\.json$' <<< "$output"
    assert_success

    if [ "${#lines[@]}" -ne 1 ]; then
        printf 'Expected exactly one model.json member, found %s:\n' "${#lines[@]}" >&2
        printf '%s\n' "$output" >&2
        return 1
    fi

    model_member="${lines[0]}"

    run tar -xOf "$layer_archive" "$model_member"
    assert_success

    run jq -e 'type == "object" and length > 0' <<< "$output"
    assert_success
}

@test "[cut=Model][tg=Model Build] given no arguments when running model build then usage instructions are displayed" {
    run $MESHERYCTL_BIN model build

    assert_failure 1
    assert_output --partial "mesheryctl model build [model-name]"
    assert_output --partial "Run 'mesheryctl model build --help'"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given excessive arguments when running model build then usage instructions are displayed" {
    run $MESHERYCTL_BIN model build "$MODEL_NAME" unexpected

    assert_failure 1
    assert_output --partial "mesheryctl model build [model-name]"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given a whitespace-only model name when running model build then usage instructions are displayed" {
    local model_name
    for model_name in "   " $'\t'; do
        run "$MESHERYCTL_BIN" model build "$model_name" --path "$MODEL_DIR"

        assert_failure 1
        assert_output --partial "mesheryctl model build [model-name]"
        refute_output --partial "does not exist"

        assert_no_model_archives
    done
}

@test "[cut=Model][tg=Model Build] given a file instead of a model directory when running model build then an error is displayed" {
    touch "$MODEL_DIR/$MODEL_NAME"

    run "$MESHERYCTL_BIN" model build "$MODEL_NAME" --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "folder $MODEL_DIR/$MODEL_NAME is not a directory"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given a file instead of a version directory when running model build then an error is displayed" {
    mkdir -p "$MODEL_DIR/$MODEL_NAME"
    touch "$MODEL_DIR/$MODEL_NAME/$MODEL_VERSION"

    run "$MESHERYCTL_BIN" model build "$MODEL_NAME/$MODEL_VERSION" --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "folder $MODEL_DIR/$MODEL_NAME/$MODEL_VERSION is not a directory"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given a nonexistent model when running model build then an error is displayed" {
    run $MESHERYCTL_BIN model build "$MODEL_NAME" \
        --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "folder $MODEL_DIR/$MODEL_NAME does not exist"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given a nonexistent version when running model build then an error is displayed" {
    initialize_model

    run $MESHERYCTL_BIN model build "$MODEL_NAME/v9.9.9" \
        --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "folder $MODEL_DIR/$MODEL_NAME/v9.9.9 does not exist"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given a model with one version when building by name then a model archive is created" {
    initialize_model

    cd "$MODEL_DIR"

    run $MESHERYCTL_BIN model build "$MODEL_NAME"

    assert_success
    assert_output --partial "Saving OCI artifact as $MODEL_NAME.tar"

    assert_model_archive "$MODEL_NAME.tar" "$MODEL_LAYER_ARCHIVE"
}

@test "[cut=Model][tg=Model Build] given an explicit model version when running model build then a versioned archive is created" {
    initialize_model

    cd "$MODEL_DIR"

    run $MESHERYCTL_BIN model build "$MODEL_NAME/$MODEL_VERSION"

    assert_success
    assert_output --partial "Saving OCI artifact as $MODEL_NAME-v0.1.0.tar"

    assert_model_archive "$MODEL_NAME-v0.1.0.tar" "$MODEL_LAYER_ARCHIVE"
}

@test "[cut=Model][tg=Model Build] given a custom source path when running model build then the archive is created in the working directory" {
    initialize_model

    run $MESHERYCTL_BIN model build "$MODEL_NAME" \
        --path "$MODEL_DIR"

    assert_success

    assert_model_archive "$OUTPUT_DIR/$MODEL_NAME.tar" "$MODEL_LAYER_ARCHIVE"
    assert_file_not_exist "$MODEL_DIR/$MODEL_NAME.tar"
}

@test "[cut=Model][tg=Model Build] given multiple model versions when building by name then an error is displayed" {
    initialize_model

    cp -R "$MODEL_DIR/$MODEL_NAME/$MODEL_VERSION" \
        "$MODEL_DIR/$MODEL_NAME/v0.2.0"

    run $MESHERYCTL_BIN model build "$MODEL_NAME" \
        --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "Command does not support multiple versions build under one image"

    assert_no_model_archives
}

@test "[cut=Model][tg=Model Build] given multiple model versions when building an explicit version then a versioned archive is created" {
    initialize_model

    cp -R "$MODEL_DIR/$MODEL_NAME/$MODEL_VERSION" \
        "$MODEL_DIR/$MODEL_NAME/v0.2.0"

    # Distinguish the versions by their packaged contents.
    printf 'selected version\n' \
        > "$MODEL_DIR/$MODEL_NAME/$MODEL_VERSION/selected-version.txt"

    printf 'unselected version\n' \
        > "$MODEL_DIR/$MODEL_NAME/v0.2.0/unselected-version.txt"

    run $MESHERYCTL_BIN model build "$MODEL_NAME/$MODEL_VERSION" \
        --path "$MODEL_DIR"

    assert_success

    assert_model_archive "$MODEL_NAME-v0.1.0.tar" "$MODEL_LAYER_ARCHIVE"

    run tar -tzf "$MODEL_LAYER_ARCHIVE"
    assert_success

    local members="$output"

    run grep -E '(^|/)selected-version\.txt$' <<< "$members"
    assert_success

    run grep -E '(^|/)unselected-version\.txt$' <<< "$members"
    assert_failure 1

    assert_file_not_exist "$MODEL_NAME.tar"
    assert_file_not_exist "$MODEL_NAME-v0.2.0.tar"
}

@test "[cut=Model][tg=Model Build] given root-level documentation files when building by name then a model archive is created" {
    initialize_model

    printf 'Model documentation\n' > "$MODEL_DIR/$MODEL_NAME/README.md"
    printf 'Test license\n' > "$MODEL_DIR/$MODEL_NAME/LICENSE"
    printf '*.tar\n' > "$MODEL_DIR/$MODEL_NAME/.gitignore"

    run $MESHERYCTL_BIN model build "$MODEL_NAME" \
        --path "$MODEL_DIR"

    assert_success

    assert_model_archive "$MODEL_NAME.tar" "$MODEL_LAYER_ARCHIVE"

    run tar -tzf "$MODEL_LAYER_ARCHIVE"
    assert_success
    assert_line "README.md"
    assert_line "LICENSE"
    assert_line ".gitignore"
}

@test "[cut=Model][tg=Model Build] given a model without version directories when running model build then an error is displayed" {
    mkdir -p "$MODEL_DIR/$MODEL_NAME"

    run $MESHERYCTL_BIN model build "$MODEL_NAME" \
        --path "$MODEL_DIR"

    assert_failure 1
    assert_output --partial "no version directory containing a model definition (model.json or model.yaml) found in $MODEL_DIR/$MODEL_NAME"

    assert_no_model_archives
}
