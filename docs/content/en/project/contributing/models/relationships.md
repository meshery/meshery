---
title: Contributing to Relationships
description: How to contribute to Meshery Models Relationships, Policies...
categories: [contributing]
aliases: [/project/contributing/contributing-relationships]
weight: 20
---

**Relationships follow a schema-defined structure.** The [Relationship schema](https://github.com/meshery/schemas/tree/master/schemas/constructs/v1beta3/relationship) (`relationships.meshery.io/v1beta3`) is the single source of truth for how relationships between components are expressed. The in-tree corpus under `models/**/relationships/` is still mostly `v1beta2`. The version shapes are compatible - Meshery Server bridges registered definitions to the `v1beta2` shape for its policy engine - but registration on current releases accepts only `v1beta2`/`v1alpha3` documents ([meshkit#1096](https://github.com/meshery/meshkit/pull/1096) adds `v1beta3`), so a definition that must register today declares `v1beta2`. Refer to the schema when defining new relationship types or selectors. See [Contributing to Schemas]({{< ref "project/contributing/contributing-schemas.md" >}}) for details.

Coding agents: use the `gen-relationship` skill in `.agents/skills/gen-relationship/` (one example of every canonical `kind` / `type` / `subType`).

[Relationships]({{< ref "concepts/logical/relationships/index.md" >}}) within [Models]({{< ref "concepts/logical/models/index.md" >}}) classify how [Components]({{< ref "concepts/logical/components.md" >}}) relate and whether they affect each other.

## Overview of Steps to Create Relationships

**Prework:**

1. [Relationship Identification](#relationship-identification)
2. [Relationship Classification](#relationship-visualizations)

**Development:**

3. [Relationship Definition](#relationship-definitions)
4. [Relationship Scopes](#relationship-scopes)

**Postwork:**

5. [Relationship Authoring Best Practices and Considerations](#relationship-authoring-best-practices-and-considerations)
6. [Relationship Contribution](#relationship-contribution)

## Prework

<a id="relationship-identification"></a>

### 1. Characterize the relationship and any specific constraints

Using your domain expertise, define the qualities of this new relationship. Identify and qualify any specific constraints to be enforced between one or more specific components within the same or different models.

For example, a Kubernetes `Service` can have a network relationship with a Kubernetes `Deployment`. That is `kind: edge`, `type: non-binding`, `subType: network`.

<details close>
<summary>Relationship Example</summary>
<pre><code class="language-json highlighter-rouge">
{
  "id": "00000000-0000-0000-0000-000000000000",
  "schemaVersion": "relationships.meshery.io/v1beta3",
  "version": "v1.0.0",
  "kind": "edge",
  "type": "non-binding",
  "subType": "network",
  "status": "enabled",
  "evaluationQuery": "",
  "metadata": {
    "description": "A Service selects Pods of a Deployment."
  },
  "model": {
    "id": "00000000-0000-0000-0000-000000000000",
    "name": "kubernetes",
    "version": "v1.0.0",
    "displayName": "kubernetes",
    "registrant": { "kind": "github" },
    "model": { "version": "" }
  },
  "selectors": [
    {
      "allow": {
        "from": [
          {
            "kind": "Service",
            "model": { "name": "kubernetes" }
          }
        ],
        "to": [
          {
            "kind": "Deployment",
            "model": { "name": "kubernetes" }
          }
        ]
      },
      "deny": {
        "from": [],
        "to": []
      }
    }
  ]
}
</code></pre>
</details>

You might *also* know that this relationship should not form when the destination is not a workload the Service can select. Encode that with `deny` in the same selector-set item.

Codify relationships using your domain expertise. The `kind`, `type`, and `subType` together pick both the visual paradigm and the evaluation policy.

#### Kind, type, and subType

`kind` is a schema enum: `hierarchical`, `edge`, or `sibling`. `type` and `subType` are open strings. Use an established combination rather than inventing one. All three are case-insensitive: Meshery lowercases them on registration and in registry filters, so `Edge` and `edge` are the same kind.

| kind | type | subType | Meaning |
|---|---|---|---|
| `hierarchical` | `parent` | `inventory` | Parent contains/scopes children. Parent identity is patched onto the child: the Namespace's name lands in each namespaced resource's `metadata.namespace`. |
| `hierarchical` | `parent` | `alias` | Child is a nested object inside the parent (Container inside Pod). |
| `hierarchical` | `parent` | `wallet` | Child configuration is held/patched into the parent (WASMFilter → EnvoyFilter). |
| `hierarchical` | `sibling` | `matchlabels` | **In-tree tagsets encoding.** Components that share labels. Schema also allows `kind: sibling`; do not mix encodings in one model. |
| `edge` | `non-binding` | `reference` | Logical name/id pointer (Deployment → ConfigMap). |
| `edge` | `non-binding` | `network` | Documented network selection without provisioning an attachment (Service → Deployment). |
| `edge` | `binding` | `network` | Connecting provisions or rewrites network identity. Rare. |
| `edge` | `non-binding` | `firewall` | Policy that allows or denies traffic (NetworkPolicy → Pod). |
| `edge` | `binding` | `permission` | Assigns identities (Role → ServiceAccount). |
| `edge` | `non-binding` | `permission` | Mentions a role or identity without binding it. |
| `edge` | `binding` | `mount` | Storage or device is attached (PVC → Pod). |
| `edge` | `non-binding` | `annotation` | Designer-only line. Set `metadata.isAnnotation: true`. No patch. |
| `edge` | `non-binding` | `alias` | Named stand-in, not nested ownership. |
| `edge` | `non-binding` | `inventory` | Rare peer index/list. Prefer hierarchical parent inventory for containment. |

`badge` is a visual paradigm only; there is no in-tree encoding. Propose a visualization before introducing `subType: badge`.

**Hierarchical `from` / `to`:** `from` is the child, `to` is the parent.

- Inventory: parent **mutates** the child.
- Alias and wallet: child **mutates** the parent.

**Binding vs non-binding:** `binding` means forming the relationship assigns, mounts, or entitles. `non-binding` means the link is real (selector, name, policy match) but does not itself provision the attachment.

<a id="relationship-visualizations"></a>

### 2. Classify relationship type and specify visual representation

Browse and pick the most appropriate visualization for this relationship by using one of the predefined relationship visualizations.

{{< relationships >}}

Once selected, note the relationship's `kind`, `type`, and `subType`. If an existing visualization does not seem appropriate, propose a new one. Use the whiteboard feature of Meshery's extensions to sketch the relationship.

## Development

<a id="relationship-definitions"></a>

### 3. Create a Relationship Definition as a JSON file

Create a relationship definition as a JSON file, placing this new definition file
into its respective model folder
(`models/<model-name>/<model-version>/<definition-version>/relationships/`,
for example,
`models/cert-manager/v1.22.0/v1.0.0/relationships/edge-non-binding-reference-certificate-ingress-tls.json`;
see [Contributing to Models]({{< ref "project/contributing/models/models/index.md" >}})).

Meshery Server seeds relationships only from each model's newest
`<model-version>` directory. Within that directory,
`getLatestModelDefDir` in
[`server/models/seed_models.go`](https://github.com/meshery/meshery/blob/master/server/models/seed_models.go)
selects the `<definition-version>` subdirectory with the most recent filesystem
modification time (`os.Stat(...).ModTime()`), not necessarily the highest
version number. When a model version has a single `<definition-version>`
subdirectory (the usual case, such as `v1.0.0`), that directory is always
selected; if multiple exist, the winner depends on local checkout modification
times, so check the directory timestamps or the output of
`GetModelDirectoryPaths` to confirm which one a given environment selects. Add
or update relationships in this selected directory, as definitions in other
version directories are not used for seeding.

When the nightly workflow
([`.github/workflows/model-generator.yml`](https://github.com/meshery/meshery/blob/master/.github/workflows/model-generator.yml))
generates a new model version with
`mesheryctl registry generate --skip-relationships`,
`carryForwardRelationshipsWithOptions` in
[`mesheryctl/internal/cli/root/registry/relationships.go`](https://github.com/meshery/meshery/blob/master/mesheryctl/internal/cli/root/registry/relationships.go)
carries forward missing relationship definitions (matched by filename) from the
closest usable older version. Existing definitions generated for the new
version take precedence, and inherited relationships whose `allow` selectors
reference a component kind that this model removed in the new version are
skipped (removed kinds referenced from other models are not detected and must
be checked manually; see
`MissingKindsFromModel` in
[`mesheryctl/internal/cli/pkg/relationships/repo.go`](https://github.com/meshery/meshery/blob/master/mesheryctl/internal/cli/pkg/relationships/repo.go)).

The nightly workflow no longer reads relationships from the Integrations
sheet ([#27828](https://github.com/meshery/meshery/pull/27828)). Relationship
definitions are maintained in the repository, so changes should be submitted
through pull requests.

A model may include any number of relationship definitions. Filename
convention: `{kind}-{type}-{subType}-<suffix>.json`.

Include:

- `schemaVersion`: `relationships.meshery.io/v1beta3` is the authoring target, but declare `v1beta2` for definitions that must register on current servers (see the note at the top of this page). Keep `v1beta2` when refining an existing in-tree file unless you are deliberately migrating it.
- `kind`: The genre of relationship (`hierarchical`, `edge`, `sibling`).
- `type`: The augmentative category (`parent`, `binding`, `non-binding`, `sibling`, …).
- `subType`: The specific visual paradigm (`inventory`, `mount`, `network`, `wallet`, `reference`, `matchlabels`, …).
- `selectors`: The scope of the relationship. One selector-set item is an OR. Inside an item, every `from` entry relates to every `to` entry - a cross-product (AND).
- `evaluationQuery`: Deprecated. Set it to `""` as every in-tree definition does; the evaluation engine ignores it and selects a policy by `kind`/`type`/`subType`.
- `metadata.description`: A characterization of the relationship, its purpose, and constraints.

You can create the JSON file in Meshery UI.

1. Open the Registry's **Relationships** tab and select **Create Relationship**.
   Enter the file name and choose the relationship's model. The registry ID
   distinguishes entries with the same name. Each entry also shows the model
   and definition versions when available.
2. In **Relationship Properties**, you can edit the relationship's definition
   `version`. The wizard sets `schemaVersion` to
   `relationships.meshery.io/v1beta2`.
3. In **Selectors**, set a kind for each `from` and `to` row under **Allow**
   and **Deny**. Enter `*` to match any kind, or remove an unused row.
   For a Service-to-Pod relationship, set the **Allow** `from` kind to
   `Service` and the `to` kind to `Pod`. Choose the Kubernetes model record
   for each endpoint.
4. Select **Next** to validate the definition. If a kind is blank, the wizard
   identifies the row to correct. Resolve any reported errors and select
   **Next** again. In **JSON Preview**, check both endpoints and select
   **Download JSON** to save the exact definition shown.

{{% alert title="Use Existing Relationships as Examples" color="info" %}}
Browse the <a href='https://github.com/meshery/meshery/tree/master/models'>existing relationships in the Meshery repository</a> and the pedagogical examples in <code>.agents/skills/gen-relationship/examples/</code>. For a prior pull request as a template, see <a href='https://github.com/meshery/meshery/pull/9880/files'>PR #9880</a>.
{{% /alert %}}

<a id="relationship-scopes"></a>

### 4. Configuring the Scope of Relationships

The extent to which a relationship affects components within a model or beyond a model is defined and controlled using scopes.

#### Global Scope

Global scope is defined using the `model` attribute in the relationship definition.

Relationships can be confined to a specific model or allowed to affect all models. For example, if the model is specified as `aws-ec2-controller`, the relationship will work for those components that belong to the `aws-ec2-controller` model.

#### Local Scope

Local scope is defined and controlled via `selectors` in the relationship definition.

Relationship selectors refine applicability. Selector details determine whether there is a match: which models and components are involved, and any constraints. Selector items combine with AND. Selector **sets** (the `selectors` array) combine with OR.

Selectors are an array. Each entry has `allow` and optional `deny`, each with `from` and `to`. Only components inside the same selector-set item relate to each other: each object in `from` relates to each object in `to`.

When many `from`/`to` combinations would otherwise force a complicated `deny`, split them into additional selector-set items.
A `deny` applies only to its own selector-set item. It does not block a matching `allow` in another item. A denied pair must match both the `from` and `to` selectors, including their kind and model restrictions.

*Note: When defining Hierarchical relationships, the `from` field represents the child component, while the `to` field represents the parent component.*

#### Actions: mutatorRef and mutatedRef

Patches copy values from one component to another when the selector matches. Both fields are nested arrays of string path segments (`string[][]`). Sequence length must match: index `i` of `mutatorRef` is copied onto index `i` of `mutatedRef`.
For relationships that compare configured fields, the source and destination values
must agree under the configured match strategy before the relationship is identified.

```json
"mutatorRef": [["config", "url"], ["config", "name"]],
"mutatedRef": [["configPatch", "value"], ["name"]]
```

`[config, url]` is patched onto `[configPatch, value]`; `[config, name]` onto `[name]`.

| Field | Role |
|---|---|
| `mutatorRef` | **Source.** JSON path of the value to read. |
| `mutatedRef` | **Sink.** Path segments of the field to patch. |
| `patchStrategy` | How to apply. Schema enum: `merge`, `strategic`, `add`, `remove`, `replace`, `copy`, `move`, `test`. The in-tree corpus and the evaluation engine use `replace` exclusively; default to `replace` unless you need different semantics. |

Paths are relative to the Meshery component document (`configuration`, `displayName`, `component.kind`, …), not the raw Kubernetes YAML root. The policy engine reads and writes a path against the same object: a leading `configuration` segment addresses the component's configuration, and any other path addresses the component envelope. An envelope field the component definition does not model, such as a top-level `name`, is not written anywhere. `_` may mark only the first array position in a path; later arrays need an explicit index. Omit `patch` when the relationship only matches (tagsets, annotation).

<details close>
<summary>Relationship Selector Example</summary>

<pre><code class="language-json highlighter-rouge">
"selectors": [
  {
    "allow": {
      "from": [
        {
          "kind": "WASMFilter",
          "model": { "name": "meshery-core" },
          "patch": {
            "patchStrategy": "replace",
            "mutatorRef": [
              ["configuration", "config"]
            ]
          }
        }
      ],
      "to": [
        {
          "kind": "EnvoyFilter",
          "model": { "name": "istio-base" },
          "patch": {
            "patchStrategy": "replace",
            "mutatedRef": [
              ["configuration", "spec", "configPatches", "_", "patch", "value"]
            ]
          }
        }
      ]
    },
    "deny": {
      "from": [],
      "to": []
    }
  },
  {
    "allow": {
      "from": [
        {
          "kind": "ConfigMap",
          "model": { "name": "kubernetes" },
          "patch": {
            "patchStrategy": "replace",
            "mutatorRef": [
              ["configuration", "metadata", "name"]
            ]
          }
        }
      ],
      "to": [
        {
          "kind": "Deployment",
          "model": { "name": "kubernetes" },
          "patch": {
            "patchStrategy": "replace",
            "mutatedRef": [
              ["configuration", "spec", "template", "spec", "containers", "_", "envFrom", "0", "configMapRef", "name"]
            ]
          }
        }
      ]
    },
    "deny": {
      "from": [],
      "to": []
    }
  }
]
</code></pre>
<br/>

The first selector-set item (WASMFilter → EnvoyFilter) is independent of the second (ConfigMap → Deployment). Use separate items when the pairs should not cross-match.

</details>

The WASMFilter example is hierarchical parent **wallet** (child config patched into the parent). The ConfigMap example is edge **reference** (a name pointer), not hierarchical inventory.

#### Understanding Relationship Policies and their Evaluation

Meshery evaluates designs with a built-in policy engine, written in Go. The engine and its policies are in [`server/policies`](https://github.com/meshery/meshery/tree/master/server/policies). It selects the policy for each definition by `kind`, `type`, and `subType`. To change the engine or add a policy, see [Contributing to Meshery Policies]({{< ref "project/contributing/contributing-policies.md" >}}).

For `POST /api/registry/relationships/evaluate`, setting `options.returnDiffOnly` to `true` returns the net changes in `design.relationships`. Meshery evaluates the complete design on each pass and matches active relationships by ID. It compares the public JSON captured before evaluation with the final public JSON, including metadata such as styles and descriptions. Changes confined to internal fields have no effect on the diff. Added and updated relationships use their final state. Relationships that were active in the submitted design and are no longer active are returned with `status: deleted`. Unchanged relationships and deletion markers for relationships that were already inactive are omitted.

Set `options.enableTrace` to `true` to include reasons in the response's existing `trace.policyActions` field. The reasons cover relationships removed during evaluation and component pairs considered by registered definitions but not linked. This is opt-in; without it, evaluation keeps its previous response behavior. Reasons identify components and configuration paths, but do not include configuration values.

In diff mode, `design.components` contains only newly added components that were successfully hydrated from the registry and are present in the final design. Omit `options.returnDiffOnly` or set it to `false` to return the complete evaluated design.

**What value should `evaluationQuery` carry?**

An empty string. The property is deprecated (see the schema's deprecation notice) and the current engine ignores it; every in-tree definition sets `""`. Older definitions may carry a rule name in the form `{kind}_{subType}_relationship`; it has no effect on evaluation.

## Postwork

<a id="relationship-authoring-best-practices-and-considerations"></a>
<a id="relationship-testing"></a>

### 5. Relationship Authoring Best Practices and Considerations

#### General

1. Use camelCase on the wire (`subType`, `mutatorRef`, `schemaVersion`).
2. Author against `relationships.meshery.io/v1beta3` (declare `v1beta2` while current servers require it - see the top of this page). Do not use `core.meshery.io/v1alpha2` or `v1beta1`.

#### Scoping

1. To apply a relationship across models, set the selector `model.name` to `*`.
   To limit it to one model, specify that model name (case sensitive); model names
   may also use regular expressions.
2. Absence or an empty value of a selector `model.name` is interpreted as the
   wildcard `*`.
3. Values for `kind`, `version`, and `model` are case-sensitive. For `kind` and
   `model`, exact values, `*`, and regular-expression patterns are supported.
4. Every endpoint must satisfy both its kind and model selector. A component in
   another model cannot satisfy a model-pinned endpoint even when its kind and
   configuration values match.
5. For a three-component binding relationship, when both selectors specify a
   nonempty `model.name` other than `*`, the intermediate binding component's
   model must match at least one of those values. If either selector omits its
   model, leaves it empty, or uses `*`, the binding component has no model
   restriction.

#### Actions

1. If a `mutatedRef` / `mutatorRef` path contains more than one array, only the first array position may be `_`; later arrays must be an explicit index (`0`, `1`, …).
2. `mutatedRef` currently does not support patching an array value itself.
3. Pair every mutator path with a mutated path. Do not swap source and sink.
4. Verify each path against the component schema in `models/<model>/.../components/<Kind>.json`.

#### Matching

1. Targets of a Relationship can be specific Components or entire Models.
2. Leave `evaluationQuery` empty (`""`); evaluation dispatches on `kind`, `type`, and `subType`.
3. `metadata.isAnnotation: true` means Meshery must not evaluate or patch the relationship.
4. Reference values and component kinds must agree when a definition uses both to identify a target. For example, a Kubernetes Event's `configuration.involvedObject.kind` must match the target component kind; matching only `configuration.involvedObject.name` is not sufficient.

#### Conflicts

1. Ensure `deny` selectors and `allow` selectors do not overlap for the same pair.
2. In the event of conflicting Relationship Definitions, the union between them is taken.
   - If we have two Relationships, one from (Component A) to (Component B and Component F), and another from (Component A) to (Component B and Component C), then it is similar to having a Relationship from Component A to Component B, C and F.
3. No relationship kind is inherently more important than another.

#### Schema Conformance

Every `mutatorRef`/`mutatedRef` path rooted at `configuration.` must resolve against the JSON schema of the component it addresses (`models/<model>/<version>/v1.0.0/components/<Kind>.json`). For a selector item belonging to the relationship's own model, that is the schema shipped in the **same** model version directory as the definition; for a selector item that references a **different** model - as a cross-model edge does - it is the schema in that model's **newest** version directory. A path that names a field the component schema does not define is written by the evaluation engine but never reaches the rendered resource - the defect behind [#21482](https://github.com/meshery/meshery/issues/21482), where an Ingress relationship patched the pre-1.22 `backend.serviceName` shape into a `networking.k8s.io/v1` component.

- **Exemptions.** The `configuration.metadata` subtree and paths rooted at `displayName` or `component` are not checked: component schemas describe the resource's `spec`, not its ObjectMeta or the Meshery component envelope.
- **Where it runs.** `server/policies/relationship_schema_conformance_test.go`, executed by the policies test workflow on every change under `models/**`.
- **When it fails, fix the path.** The `knownUnresolvedMutationPaths` allowlist exists only for known pre-existing defects, and cites the open follow-up issue tracking their repair ([#21490](https://github.com/meshery/meshery/issues/21490)). An allowlisted entry must keep failing, so repairing one of those definitions means deleting its line in the same pull request.

<a id="relationship-contribution"></a>

### 6. Contribute your relationship to the Meshery project

Submit a pull request to the Meshery repository with your new relationship definition, so that all users can benefit from the relationship(s) you have defined.

Keeping your relationship definition in a separate file allows for easier management and review of the relationship(s) you have defined.

{{% alert title="Keeping your custom Relationships private" color="info" %}}
Alternatively, if you would like to keep the relationship definition private, you can bundle your relationship(s) in a custom model and import the custom model into your Meshery deployment. Your private relationship definition(s) will be registered in your Meshery Server's <a href='{{< ref "concepts/logical/registry.md" >}}'>registry</a> and available for use within your Meshery deployment.
{{% /alert %}}

For more information refer - [Model - Construct Models in Meshery](https://docs.google.com/document/d/16z5hA8qVfSq885of9LXFUVvfom-hQXr-6oTD_GgoFmk/edit)
