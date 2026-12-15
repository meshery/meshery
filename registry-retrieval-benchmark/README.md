# Meshery Registry retrieval benchmark — foundation

This directory defines a reproducible benchmark specification for 15
natural-language intents over Meshery Models, Components, and Relationships
for [meshery/meshery#20995](https://github.com/meshery/meshery/issues/20995).

**This PR establishes documentation and layout only:** the README, dataset
schema, version/snapshot policy, and ignore rules. Configuration and snapshot
metadata arrive in Foundation PR 2; benchmark and normalized records arrive
in Foundation PR 3. Extraction/audit, evaluation, and reports follow later.

## Why this directory is outside `models/`

Keep `registry-retrieval-benchmark/` at the repository root, beside `models/`.
It describes Registry definitions; it is not a Meshery Model. Keeping it
outside `models/` prevents Model discovery and registration from treating
benchmark files as Model definitions.

## Pinned snapshot and Model versions

The benchmark design is grounded in
[meshery/meshery](https://github.com/meshery/meshery) commit
`7034966103560a3ef00ae0b2ff5787c59c5ee5b3` (2026-12-12), snapshot
`meshery-7034966-20261213T131004Z`.

The rule is highest semantic version from `model.json` → `model.version`,
excluding prereleases. Directory names are not authoritative; one version
is selected per Model.

| Model | Selected version |
|---|---:|
| `aws-ec2-controller` | `v1.27.2` |
| `aws-iam-controller` | `v1.14.0` |
| `aws-lambda-controller` | `v1.21.0` |
| `aws-rds-controller` | `v1.16.0` |
| `kube-prometheus-stack` | `94.5.0` |
| `kubernetes` | `v1.37.1` |

For Kubernetes, `v1.38.0-rc.1` exists in the snapshot, but stable
`v1.37.1` is selected. The full policy is in
[`docs/version_and_snapshot_policy.md`](docs/version_and_snapshot_policy.md).

## Dataset contract

The planned dataset has 15 intents: 13 `primary`, one
`diagnostic_known_broken` (`mrb-014`), and one `negative_abstention`
(`mrb-015`). It defines 34 expected Components and 18 expected
Relationships. The schema also represents ineligible Relationships,
ambiguous kinds, and entities that must not resolve. These categories
remain separate from positive expected results.

Expected Components follow the **minimal sufficient set**: include only
the smallest set needed to express the requested capability, including
required Relationship endpoints. Do not add optional infrastructure merely
because it commonly appears in a production stack. A resource described
as already existing is out of scope unless needed by an expected
Relationship or by the requested capability.

An expected Relationship must exist in the pinned snapshot, connect expected
Components within the same selector block, support the requested capability,
and be eligible under the exclusion policy. Ineligible or known-broken
Relationships are evidence of Registry gaps or exclusions, not positive
ground truth.

## Review state and maintainer decisions

The intended review distribution is 12 `pending_review`, 3 `draft`, and
0 `verified`. No record is represented as semantically approved; manual
verification remains a separate review step.

| Record | Preserved decision |
|---|---|
| `mrb-009` | Keep `aws-ec2-controller.Instance`; the missing valid Role → Instance relationship is a Registry gap. |
| `mrb-013` | Only `kube-prometheus-stack` Prometheus and ServiceMonitor are expected; same-kind Components from other Models are not interchangeable. |
| `mrb-014` | Remains `diagnostic_known_broken`, outside primary scoring. |
| `mrb-015` | Remains `negative_abstention`, with no positive expected Component. |

For `mrb-002`, expected Components remain `Ingress` and `Service`;
the existence of a `Service → Deployment` Relationship does not add
Deployment to the expected set.

## Exclusions and unresolved findings

Five exclusions from [meshery/meshery#24616](https://github.com/meshery/meshery/issues/24616)
remain in force:

| Exclusion | Snapshot observation |
|---|---|
| `aws-iam-controller` Role → Function | Reference-count mismatch. |
| `aws-iam-controller` Role → ServiceAccount | Reference-count mismatch. |
| `dapr` Subscription → Container | Mismatch in `1.15.5` and `1.17.0-rc.7`; absent from stable `1.16.5`. |
| `azure-cdn` Route → RuleSet | References empty; retain pending human confirmation. |
| `azure-cdn` Route → AfdOriginGroup | References empty; retain pending human confirmation. |

Other recorded source concerns include AWS Relationships naming Models
without corresponding directories, an invisible U+200E in one Kubernetes
Relationship filename, and filenames whose `edge-binding-*` prefix can
disagree with the definition's `type` field. The definition field is used.

Five expected Relationships have suspected field-mapping/schema mismatches;
they remain review questions, not automatic exclusions:
`mrb-007` (`homji`, `keceb`) uses RoleBinding `spec.roleRef` and/or
`spec.subjects` where the schema has top-level `roleRef` and `subjects`;
`mrb-009` (`tvjwa`) uses InstanceProfile `spec.roles` where the schema has
`role` / `roleRef`; and `mrb-012` (`ysrdb`, `fhodz`) uses Lambda
`vpcConfig.subnetIds` / `securityGroupIds` where the schema has
`subnetIDs` / `securityGroupIDs`.

`mrb-009` also records the absence of an Instance ↔ InstanceProfile
Relationship despite the EC2 Instance schema's `spec.iamInstanceProfile`.
These observations do not establish semantic correctness and remain subject
to human and maintainer review.

## Provenance and planned layout

The dataset contract retains pinned source paths, SHA-256 hashes, GitHub
permalinks, selected versions, and configuration hashes. Component schema
content is not duplicated; its byte count and SHA-256 are recorded. The
184 raw Model and Relationship definition copies are not intended to be
committed; later extraction/audit tooling will regenerate and hash-check
them from the pinned source commit.

The record format is specified in
[`docs/benchmark_dataset_schema.md`](docs/benchmark_dataset_schema.md).
The complete directory is introduced incrementally:

```text
registry-retrieval-benchmark/
├── .gitignore
├── README.md
├── config/                  # Foundation PR 2
├── data/                    # Foundation PR 2 and PR 3
│   └── normalized/
├── docs/
│   ├── benchmark_dataset_schema.md
│   └── version_and_snapshot_policy.md
├── tools/                   # Extraction/audit and evaluation stages
├── tests/
└── reports/                 # Reports stage
```

The maintainer-approved sequence is: (1) documentation/layout;
(2) configuration and snapshot; (3) generated benchmark data;
(4) extraction and audit; (5) evaluation and regression tests; and
(6) reproducible reports. A future re-pin must coordinate the source
commit, snapshot, ground truth, and scores as one reviewable change.
