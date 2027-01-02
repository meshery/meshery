# Meshery Registry retrieval benchmark - foundation

This directory defines a reproducible benchmark specification for
natural-language intents over Meshery Models, Components, and Relationships
for [meshery/meshery#20995](https://github.com/meshery/meshery/issues/20995).

The benchmark lands in stages, in the sequence below. Stage 1 added this
README, the dataset schema, the version/snapshot policy, and ignore rules.
Stage 2 came in two PRs: the Model selection config
(`config/selection.yaml`), the Relationship exclusion manifest
(`config/exclusions.yaml`) and the snapshot record (`data/snapshot.json`),
then the intent specs and ground-truth review metadata (`config/`).
Stage 3 added the records (`data/benchmark.jsonl`) and the normalized
Registry data (`data/normalized/`). Stage 4 starts with the extractor
(`tools/extract.py`); the builder, audit, evaluation, and reports follow.

## Why this directory is outside `models/`

Keep `registry-retrieval-benchmark/` at the repository root, beside `models/`.
It describes Registry definitions; it is not a Meshery Model. Keeping it
outside `models/` prevents Model discovery and registration from treating
benchmark files as Model definitions. This root placement was agreed with the maintainer ([#20995](https://github.com/meshery/meshery/issues/20995#issuecomment-7723873811)).

## Pinned snapshot and Model versions

The benchmark design is grounded in
[meshery/meshery](https://github.com/meshery/meshery) commit
`7034966103560a3ef00ae0b2ff5787c59c5ee5b3` (2026-12-12), snapshot
`meshery-7034966-20261213T131004Z`.

One version is selected per Model: the highest semantic version from
`model.json` → `model.version`, excluding prereleases. That rule, the
selected versions, and the re-pinning procedure are in
[`docs/version_and_snapshot_policy.md`](docs/version_and_snapshot_policy.md).

## Dataset contract

The dataset defines 34 expected Components and 18 expected
Relationships. Its intent count, scoring groups, and review-status
distribution are specified in
[`docs/benchmark_dataset_schema.md`](docs/benchmark_dataset_schema.md).
The schema also represents ineligible Relationships, ambiguous kinds, and
entities that must not resolve. These categories remain separate from
positive expected results.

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

No record is represented as semantically approved; manual verification
remains a separate review step.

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
| `azure-cdn` Route → RuleSet | Reference-count mismatch: 3 `mutatorRef` against 6 `mutatedRef`; retain pending human confirmation. |
| `azure-cdn` Route → AfdOriginGroup | Reference-count mismatch: 3 `mutatorRef` against 6 `mutatedRef`; the first three pairs are correct and the extra `ruleSets` references are dropped; retain pending human confirmation. |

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

## Regenerating the Registry data

`tools/extract.py` rebuilds `data/normalized/` and `data/snapshot.json`
from a clean meshery/meshery checkout at the pinned commit. The benchmark
directory does not exist at that commit, so check it out in a second
treehouse worktree and run the tool from your branch:

```bash
git -C <pinned-worktree> checkout --detach 7034966103560a3ef00ae0b2ff5787c59c5ee5b3
python3 registry-retrieval-benchmark/tools/extract.py --src <pinned-worktree>
```

It needs Python 3.9+, PyYAML and git, and its tests run with
`python3 -m unittest discover -s registry-retrieval-benchmark/tests`. On
the pinned commit the normalized files come out byte-identical, and
`snapshot.json` keeps its ID and `extracted_at`; only `exclusion_recheck_at`
changes. With `MESHERY_PINNED_CHECKOUT=<pinned-worktree>` set, the tests
check that too. Re-pinning to another commit requires `--expect-commit`.
Every file it reads must match the commit byte for byte, so a checkout
that converts line endings is refused. The exclusion recheck details go to
the git-ignored `data/raw/`.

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
├── config/
│   ├── exclusions.yaml
│   ├── ground_truth_review.yaml
│   ├── intent_specs.yaml
│   └── selection.yaml
├── data/
│   ├── benchmark.jsonl
│   ├── normalized/
│   └── snapshot.json
├── docs/
│   ├── benchmark_dataset_schema.md
│   └── version_and_snapshot_policy.md
├── tools/
│   └── extract.py
├── tests/
│   └── test_extract.py
└── reports/
```

The maintainer-approved sequence ([agreed on #20995](https://github.com/meshery/meshery/issues/20995#issuecomment-7740952118)) is: (1) documentation/layout;
(2) configuration and snapshot; (3) generated benchmark data;
(4) extraction and audit; (5) evaluation and regression tests; and
(6) reproducible reports. A future re-pin must coordinate the source
commit, snapshot, ground truth, and scores as one reviewable change.
