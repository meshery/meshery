# Benchmark Dataset Schema

This document describes the dataset format used by the Meshery Registry
retrieval benchmark for issue #20995.

The dataset is pinned to Meshery commit:

`7034966103560a3ef00ae0b2ff5787c59c5ee5b3`

## 1. File formats

The benchmark uses JSON Lines (`.jsonl`) for intent and normalized entity
records. Each non-empty line is an independent JSON object.

The YAML configuration files define Model selection, version policy,
Relationship exclusions, intent specifications and ground-truth review
metadata.

## 2. Benchmark intent records

File: `data/benchmark.jsonl`

Each record describes one natural-language retrieval intent and its
expected Registry entities.

The planned dataset will contain 15 records, identified by unique `benchmark_id` values. `data/benchmark.jsonl` ships in the later staged data PR and is not part of this documentation PR.

### Top-level fields

| Field | Description |
|---|---|
| `schema_version` | Benchmark record schema version. |
| `benchmark_id` | Stable unique identifier, such as `mrb-001`. |
| `query` | Natural-language retrieval request. |
| `category` | Intent category. |
| `difficulty` | Relative difficulty classification. |
| `scoring_group` | Primary, diagnostic or negative-abstention group. |
| `expected_behavior` | Expected retrieval or abstention behavior. |
| `expected_models` | Expected Meshery Models. |
| `expected_components` | Expected Components. |
| `expected_relationships` | Expected eligible Relationships. |
| `ineligible_relationships` | Known ineligible Relationship evidence. |
| `must_not_resolve` | Entities that must not be returned as valid results. |
| `ambiguous_kinds` | Kind ambiguity information across Models. |
| `provenance` | Source snapshot and configuration provenance. |
| `reviewer_hints` | Author notes and questions for human review. |
| `verification` | Provisional review and Registry identity metadata. |

Arrays may be empty for an individual intent. An empty array does not mean
that the corresponding field is absent from the dataset schema.

## 3. Expected Model references

Each entry in `expected_models` contains:

| Field | Description |
|---|---|
| `entity_key` | Stable Model identity, including its version. |
| `name` | Meshery Model name. |
| `version` | Selected Model version. |
| `registry_id` | Registry identifier, null when unavailable in the source snapshot. |
| `registry_id_status` | Status of Registry identity information. |
| `definition_ref` | Reference to the pinned Model definition. |

The `definition_ref` object contains:

- `source_path`: path in the pinned Meshery source snapshot.
- `source_url`: GitHub permalink to the definition at the pinned commit.
- `sha256`: SHA-256 hash of the source definition.

## 4. Expected Component references

Each entry in `expected_components` contains:

| Field | Description |
|---|---|
| `entity_key` | Stable Component identity. |
| `display_name` | Component display name. |
| `model` | Owning Model. |
| `model_version` | Selected Model version. |
| `kind` | Component kind. |
| `api_version` | Kubernetes or resource API version. |
| `registry_id` | Registry identifier, null when unavailable in the source snapshot. |
| `registry_id_status` | Status of Registry identity information. |
| `definition_ref` | Pinned source path, permalink and SHA-256 hash. |

Component identity is Model-specific. A Component with the same kind in
another Model is not automatically the same expected entity.

## 5. Expected Relationship references

Each entry in `expected_relationships` identifies an eligible Relationship.

Fields include:

- `entity_key`: stable Relationship identity.
- `host_model`: Model containing the Relationship definition.
- `model_version`: selected Model version.
- `kind`: Relationship kind.
- `type`: Relationship type.
- `sub_type`: Relationship subtype.
- `from`: source endpoint, represented by Model and kind.
- `to`: target endpoint, represented by Model and kind.
- `semantic_signature`: normalized semantic identity.
- `registry_id`: Registry identifier, null when unavailable in the source snapshot.
- `registry_id_status`: Registry identity status.
- `definition_ref`: pinned source path, permalink and SHA-256 hash.

Relationship endpoints are represented explicitly by their `model` and
`kind`. The endpoint definitions must be interpreted together with the
Relationship's selector information in the normalized source data.

## 6. Ineligible Relationships

`ineligible_relationships` records Relationship definitions that are
present in the pinned source snapshot but must not become positive expected
ground truth.

Entries retain their source identity, endpoints, definition reference,
eligibility evidence and `ineligible_reasons`.

Reasons can include missing endpoint Model directories, definition or
reference mismatches, and exclusion-policy decisions.

An ineligible Relationship is recorded as diagnostic or Registry-gap
evidence. It is not a positive expected Relationship.

## 7. Negative and ambiguous evidence

### must_not_resolve

This field records entities that should not be resolved as valid Components.

For example, the negative-abstention intent for `RollbackPolicy` records:

- `kind`: the requested kind.
- `absent`: whether it is absent from the scanned source.
- `matches`: matching source definitions.
- `files_scanned`: number of scanned component files.
- `scope`: the search scope used to establish absence.

### ambiguous_kinds

Each entry records:

- `kind`: the potentially ambiguous Component kind.
- `expected_model`: the Model expected by the intent.
- `also_in_models`: other Models containing that kind.
- `also_in_models_count`: number of other Models.
- `scope`: scope used for the ambiguity check.

This information supports diagnostics. It does not grant credit to a
same-kind Component from the wrong Model.

## 8. Provenance

The `provenance` object ties each intent to the pinned source snapshot.

Its fields include:

| Field | Description |
|---|---|
| `git_commit` | Full pinned Meshery commit. |
| `snapshot_id` | Stable snapshot identifier. |
| `source` | Source repository and Model directory reference. |
| `commit_date` | Source commit date. |
| `extracted_at` | Extraction timestamp. |
| `exclusion_recheck_at` | Exclusion recheck timestamp. |
| `selection_config_sha256` | Hash of the Model selection configuration. |
| `exclusion_manifest_sha256` | Hash of the exclusion manifest. |
| `tool_version` | Version of the extraction tooling. |

The snapshot-level record is also stored in `data/snapshot.json`.

## 9. Verification and review metadata

The `verification` object separates human review state from the benchmark
ground truth itself.

It contains:

- `status`: provisional review status.
- `status_reason`: explanation of the current status.
- `manual_review`: reviewer, review timestamp and notes.
- `registry_ids`: Registry identity metadata.

The planned dataset will contain:

- 12 `pending_review` records.
- 3 `draft` records.
- 0 `verified` records.

No record is considered manually verified in this revision.

## 10. Normalized source records

The normalized source data is stored in three files under
`data/normalized/`.

### models.jsonl

Contains normalized Model records, including:

- Model identity and selected version.
- Definition and schema versions.
- Model status and categorization.
- Component and Relationship counts.
- Source directory and source path.
- Source SHA-256 hash.
- Version-selection evidence.
- Registry identity status.

### components.jsonl

Contains normalized Component records, including:

- Component entity identity.
- Model and Model version.
- Kind and API version.
- Display name and description.
- Source file and source path.
- Source SHA-256 hash.
- Schema byte count and schema SHA-256 hash.
- Registry identity status.

The full Component schema is not duplicated in the normalized dataset.
Its source path, size and hash provide traceability.

### relationships.jsonl

Contains normalized Relationship records, including:

- Relationship entity identity.
- Host Model and Model version.
- Relationship kind, type and subtype.
- Source and target selectors.
- Mutated and mutator references.
- Semantic signature.
- Eligibility and exclusion information.
- Source path and SHA-256 hash.
- Registry identity status.

The normalized Relationship records in this dataset do not contain
`raw_copy` pointers.
The original Relationship definition remains traceable through
`source_path`, its pinned source permalink and SHA-256 hash.

## 11. Scoring groups

The `scoring_group` field distinguishes three kinds of benchmark records:

| Group | Planned count | Purpose |
|---|---:|---|
| `primary` | 13 | Ordinary positive retrieval intents. |
| `diagnostic_known_broken` | 1 | Diagnostic handling of a known-broken Relationship. |
| `negative_abstention` | 1 | Tests whether retrieval abstains when the requested entity is absent. |

These groups remain separate. Diagnostic and negative records must not be
silently treated as ordinary positive retrieval cases.

## 12. Dataset review principles

The dataset follows the minimal-sufficient-set policy:

- Include only Components needed to express the requested capability.
- Include endpoints of required eligible Relationships.
- Do not add optional production infrastructure merely because it is
  commonly deployed alongside the requested capability.
- Keep known-broken or ineligible Relationships separate from positive
  expected ground truth.
- Preserve unresolved review questions instead of silently changing
  expected entities.
- Keep all records provisional until manually reviewed.

The schema documents the planned dataset representation. It does not
independently establish that an intent or its expected ground truth is
semantically correct.
