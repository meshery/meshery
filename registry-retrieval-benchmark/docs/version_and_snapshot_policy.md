# Version and snapshot policy

The benchmark uses a **pinned Meshery Git source snapshot** as its stable
version authority. A running Registry is separate, time-dependent evidence
and must not silently change canonical benchmark ground truth.

## Pinned source

- Repository: <https://github.com/meshery/meshery>
- Commit: `7034966103560a3ef00ae0b2ff5787c59c5ee5b3` (2026-12-12)
- Snapshot ID: `meshery-7034966-20261213T131004Z`

Expected Model, Component, and Relationship definitions are tied to this
commit. Their references retain source paths, SHA-256 hashes, and GitHub
permalinks pointing to the pinned revision.

## Model version selection

Select the **highest semantic version, excluding prereleases**:

- Read the version from `model.json` → `model.version`; do not infer it
  from a directory name.
- Exclude any version carrying a prerelease identifier (for example `-alpha`, `-beta`, `-rc`, `-dev`, `-preview`, or `-next.1`).
- Use one selected version per Model throughout the benchmark.
- A higher prerelease may be recorded for context but does not replace the
  highest stable version.

| Model | Selected version |
|---|---:|
| `aws-ec2-controller` | `v1.27.2` |
| `aws-iam-controller` | `v1.14.0` |
| `aws-lambda-controller` | `v1.21.0` |
| `aws-rds-controller` | `v1.16.0` |
| `kube-prometheus-stack` | `94.5.0` |
| `kubernetes` | `v1.37.1` |

Kubernetes `v1.38.0-rc.1` is present in the snapshot, but `v1.37.1`
remains selected because prereleases do not define stable ground truth.

## Why the sources stay separate

A pinned snapshot makes expected answers stable and scores comparable.
A running Registry may register different Model versions depending on the
Meshery build and registration state. Such version drift is context, not
a reason to rewrite the pinned benchmark. A prerelease in a running server
does not become the benchmark's stable expected version.

A later live cross-check may report the server build, registered Model
versions, and matching Registry identities. It must remain separate from
the canonical benchmark and must not write live versions or IDs back into
the pinned records. Live-check tooling, captured results, and reports
come in a later stage.

## Snapshot record

`data/snapshot.json` records the pinned commit, the selected versions,
and the SHA-256 of `config/selection.yaml` and `config/exclusions.yaml`.

Its `counts` cover every definition in the selected Model versions at the
pinned commit: 222 Components and 178 Relationships. They are the
extracted inventory, not the benchmark's expected sets (34 Components and
18 Relationships), which live in `data/benchmark.jsonl`.

`relationships_eligible` counts the Relationships that may appear in
expected answers. Each of the others has one reason, listed in
`relationships_ineligible_by_reason`.

Extractor 0.2.0 reads mutator and mutated references from both sides of a
Relationship and from binding `match` blocks; 0.1.0 read only `from`
mutators and `to` mutated paths. It also marks a Relationship that passes
every other check ineligible (`no_mutator_mutated_pair`) when the engine
policy for its type at the pinned commit (`server/policies`) can never
patch it: edge non-binding and hierarchical inventory Relationships need a
`patch` mutatorRef on one side and a mutatedRef on the other, and edge
binding ones need that or a `match` block in which an item with a
mutatorRef pairs with one on the other side that has a mutatedRef. The
engine can still identify a binding whose `match` refs all sit on one
side, but it never patches one.

That reclassified eight kubernetes Relationships, none expected in any
intent, so `relationships_eligible` went from 153 to 145:

- `edge-binding-mount-hgsyx` (CSIDriver -> Node): 1 mutatorRef against 2
  mutatedRef on its Node side, so index pairing writes the Node's name
  into VolumeAttachment `spec.attacher`
  (`ref_count_mismatch_not_in_manifest`).
- The PriorityClass references to CronJob, DaemonSet, Job, ReplicaSet and
  StatefulSet: mutatorRef on both sides and no mutatedRef.
- `edge-sibling-matchlabels-bsxnr` (Deployment -> Pod): typed non-binding,
  with mutatedRef only.
- `edge-binding-firewall-kllzw` (Pod -> Pod): typed non-binding, with refs
  only in `match` blocks, which non-binding Relationships do not use.

The pinned commit and `extracted_at` are unchanged because the source is
the same; the `semantic_signature` values changed because they now include
all references.

Extractor 0.3.0 widens `semantic_signature` to deny entries, `match`
blocks (each side's items with their kind and refs, and label `refs`) and
`match_strategy_matrix`, which the engine uses to compare values when it
identifies a pair. IDs and other model metadata stay out, and so does
`patchStrategy`, which `server/policies` does not read. A definition with
none of these keeps its 0.2.0 signature, so 40 changed: the 9
Relationships with `match` blocks, the 2 with deny entries
(`edge-non-binding-network-duixv` and
`hierarchical-parent-inventory-kmjea`) and the 33 with match strategies,
some in more than one group. The references to `homji` in `mrb-007` and to
`fmlwc` and `qvwox` in `mrb-013` follow, and each record's `provenance`
carries the new `tool_version` and recheck time.

The same version compares `patch` refs in the one direction the engine
pairs them (from's mutatorRef with to's mutatedRef when both are set,
otherwise to's mutatorRef with from's mutatedRef) instead of adding up both
sides, and checks every file it reads against the commit's version of that
file. Neither changes a pinned Relationship; eligibility and the counts
are as in 0.2.0.

Exclusion entries only match Relationships of the selected Models.
`exclusion_entries_matched` lists the ones that did. Entries for other
Models (azure-cdn and dapr today) stay in the manifest as the record of
the reported breakage and match nothing in this snapshot.

## Re-pinning

Refreshing the benchmark requires an explicit new Meshery commit and
snapshot identifier. Selected versions, source references, hashes,
ground truth, and resulting evaluation scores must be reviewed together.
A live Registry check must never re-pin or mutate the canonical snapshot
as a side effect.

`tools/extract.py` names a new snapshot
`meshery-<commit[:7]>-<selection_config_sha256[:8]>-<UTC time>`; running it
again on the same commit with the same `selection.yaml` keeps the existing
ID. The current ID predates the selection part.
