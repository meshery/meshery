# server/tools

Developer tools that are not part of the server binary.

They are a separate Go module (`server/tools/go.mod`), because `schemaparity` needs qri-io/jsonschema, which the server no longer depends on since #24949. Run them from this directory:

```bash
cd server/tools
```

The tools' `go.mod` pins kin-openapi to the same version as the root `go.mod`, so the parity phase compares the kin-openapi the server actually runs. Bump the two together; `TestKinOpenAPIVersionMatchesServer` fails if they differ.

Because it is a separate module, the root `go test ./server/...` and lint runs don't include these tools; CI runs their tests from this directory.

## schemasurvey

Reports which JSON Schema and OpenAPI features the component schemas in `models/` use: `$schema` declarations, OpenAPI-only keywords (`nullable`, `example`, …), JSON Schema-only keywords, `$ref` targets, `x-*` extensions and `format` values. Keywords are counted by position, so a property *named* `nullable` is not counted as the keyword.

```bash
go run ./schemasurvey -models ../../models [-json survey.json]
```

## schemaparity

Compares qri-io/jsonschema (the validator `validateWorkload` used before #24949) with kin-openapi on the same component schemas. It backs the validator decision in [#24633](https://github.com/meshery/meshery/issues/24633).

```bash
# Can each validator load every schema? (load failures surface as "failed to create schema: …")
go run ./schemaparity -phase load -models ../../models

# Is null accepted by every "nullable: true" subschema?
go run ./schemaparity -phase nullable -models ../../models

# Generated valid configs plus single-field mutations per component; reports every disagreement.
go run ./schemaparity -phase parity -models ../../models -out parity.json

# Load and validate timings for specific component definitions.
go run ./schemaparity -phase latency ../../models/kubedb-crds/2026.11.15/v1.0.0/components/Milvus.json
```

For each component, the parity phase builds two configs that should be valid (required fields only, and all properties to depth 3). If both validators accept the full config, it applies up to 60 single-field mutations across the schema: wrong type, `null`, missing required field, enum, bounds, length, `minItems`, invalid `format`, and `null` on a `nullable` field (which should be accepted). Each result is classed as both accept, both reject, or accepted by only one validator, with examples of every disagreement.

Every phase reports the component definition files it could not use: files that are not valid JSON or not shaped like a component definition, and files with an empty schema. The parity phase also sets aside, and counts separately:

- schemas a validator can't load, or that make a validator panic
- schemas with a `$ref` that kin-openapi can't resolve without a loader, so its "found unresolved ref" error isn't counted as a rejection
- length mutations above a 64 KiB budget, so a huge `maxLength` can't exhaust memory

Generated numbers stay within `minimum`/`maximum`, `exclusiveMinimum`/`exclusiveMaximum` (boolean and numeric forms) and `multipleOf` whenever the bounds can be met.

The latency phase only reports valid-path timings when both validators accept the generated instance. It times the first mutation that both validators reject as the invalid path, and prints `n/a` with the reason otherwise. `-runs` sets the runs per measurement (the median is reported) and must be at least 1.

`kinopts.go` holds the kin-openapi options the server's validation uses:

- **Concise errors.** By default, a kin-openapi `SchemaError` embeds the failing subschema and value as indented JSON. On nested Kubernetes schemas that makes `invalid settings: …` messages several KB long, and formatting them is the main cost of rejecting a config.
- **`ipv4` / `ipv6` format validators.** These are set per call, not through the global `Define*Format` helpers, so `oneOf` branches that depend on them (for example Gateway API addresses) keep their meaning.

The tests include the concurrent two-schema case from #24533. `TestKinConcurrentTwoSchemasLoadPerCall` and `TestKinConcurrentTwoSchemasShared` must pass under `go test -race`. `TestQriConcurrentTwoSchemasNoLock` is a control that reproduces the original race with qri-io's shared schema instance; it only runs with `QRI_CONTROL=1` and is expected to fail.
