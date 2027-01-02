---
title: Policies
description: Meshery Policies enable you with a broad set of controls and governance of the behavior of systems under Meshery's management.
---

Policies offer an evaluation algorithm to ensure desired behavior enforcement. Policies can be applied to components and relationships, defining rules and actions based on predefined conditions.

## Policy Evaluation

The relationships are a powerful way to design your infrastructure and each of them is backed by one or more policies. Policies evaluate designs for potential relationships and then decide whether to create/delete/update the relationships.


[![Meshery Models Policy Evaluation](./images/meshery-models-policy-evaluation.svg
)](./images/meshery-models-policy-evaluation.svg)

Meshery Server has a built-in policy engine implemented natively in Go. Currently, Meshery Server is the only place where the policy evaluations occur. Policy evaluation is invoked each time a design is updated, and each time a design is imported. By default, policies evaluate for all registered relationships.

### Engine Behavior

Each evaluation cycle visits every registered policy and applies it to the current design in three phases:

- **Identify** — propose new relationships from the policy's selectors and the matching component configuration. The hierarchical parent-child policy, for example, connects a Pod that declares `namespace: production` to the `Namespace/production` declaration in the same design.
  For hierarchical parent-child, wallet, and edge non-binding relationships, definitions in the Kubernetes model
  do not link two components that set different `metadata.namespace` values. A Deployment, for example, is not linked to a PersistentVolumeClaim of the same name in another namespace. A component that sets no namespace can still be linked, and so can a cluster-scoped resource such as a `PersistentVolume`, `StorageClass`, or `PriorityClass`, whose `metadata.namespace` is ignored. This Kubernetes check does not apply to definitions that compare `metadata.namespace` themselves, or to definitions in other models.
  Edge binding relationships in the Kubernetes model apply this same rule independently to each pair (`from`–binding and binding–`to`): namespaced pairs such as `Role`–`RoleBinding` and `Pod`–`PersistentVolumeClaim` must share a namespace when both set `metadata.namespace`, while a selector side that compares `metadata.namespace` itself (such as `RoleBinding`–`ServiceAccount` subjects), components without `metadata.namespace`, and cluster-scoped resources remain allowed. Existing stored binding edges whose endpoints later diverge across namespaces are retired without modifying or clearing the binding's fields.
  Plain selector kinds require exact kind matches (rather than substring matches) across models in selector feasibility checks, patch application, and `cert-manager` edge non-binding validation, while regex and wildcard patterns still use `matchName`. Deny selectors and inventory addition/deduplication still match selector kinds with unanchored `matchName` regex matching, so definitions that must avoid substring matches there need explicit anchors (such as `^API$`); when inventory auto-addition creates a parent component, it strips exact `^...$` anchors around a literal kind.
  Definitions in the `cert-manager` model apply their own checks during **Identify** (and **Validate** for edge non-binding relationships, as well as **Apply side effects**): namespaced components (`Issuer`, `Certificate`, `Ingress`, or components with `metadata.isNamespaced: true`, excluding `ClusterIssuer`) must share the same `metadata.namespace` (defaulting omitted or empty values to `default` and rejecting non-string values), while `ClusterIssuer` relationships remain cross-namespace; and `Certificate` pairs with `Issuer` or `ClusterIssuer` must match `spec.issuerRef.group` (default `cert-manager.io`) and `spec.issuerRef.kind` (default `Issuer`), rejecting non-string values.
  When a relationship's selectors include `mutatorRef` and `mutatedRef` paths,
  identification uses the configured values at those paths and requires them to agree
  under the configured match strategy.
- **Validate** — mark existing relationships deleted when their endpoints no
  longer satisfy the policy (the from or to component was removed, its kind /
  labels no longer match, or an edge non-binding `cert-manager` relationship fails
  the `cert-manager` checks above).
  Pending relationships remain pending until their components become available.
- **Apply side effects** — patch component configuration when a relationship requires it. A binding relationship copies a value from its mutator endpoint into a field on the bound component, and reverses that patch on deletion. For pending `cert-manager` relationships, forward patches allow an omitted or empty `spec.issuerRef.kind` on a `Certificate` to be populated from a connected `ClusterIssuer` when `spec.issuerRef.name` is also omitted or empty (while `Issuer` relationships default `spec.issuerRef.kind` to `Issuer`).

**Built-in policies**

Each policy is responsible for a specific relationship, matched by its `kind` / `type` / `subType`:

- **Hierarchical parent-child** (`hierarchical` / `parent` / `inventory`) connects components that nest naturally (Namespace owning Deployments, Deployment owning Pods).
- **Hierarchical alias** (`hierarchical` / `parent` / `alias`) declares an alias node that resolves to a path inside another component (a container port, for example).
- **Inventory** (`hierarchical` / `parent` / `inventory`) auto-adds parent declarations when a child references a parent that is not yet present in the design.
- **Sibling matchLabels** (type `sibling`) groups components that share the same value at a configured field path (typically labels).
- **Edge non-binding** (`edge` / `non-binding`) is a logical reference between two components, with no configuration mutation.
- **Edge binding** (`edge` / `binding`) is a 3-party relationship (from, binding, to) that patches both endpoints through the binding component.

The same Go codebase is built for two targets: the native server binary that ships with Meshery Server, and a `js/wasm` WebAssembly module that runs the identical evaluation logic in the browser, enabling client-side relationship evaluation in the Meshery UI without a server round trip.


In any given Meshery deployment, you can reference and search the full set of registered policies (in Meshery's internal registry) using either of Meshery's client interfaces.

{{% alert color="info" title="Viewing Relationships and Policies" %}}
Policies are evaluated for registered relationships rather than listed as
standalone entries. You can view the relationships and their policy definitions
in either client interface:

- **Using Meshery UI**: Navigate to *Settings*, then to *Registry*, and select
  the *Relationships* tab.
- **Using Meshery CLI**: Run `mesheryctl relationship list` to list registered
  relationships. To view a model's relationship definitions, run
  `mesheryctl relationship view <model-name>`.
{{% /alert %}}

<!-- There are different points in time in which policy evaluations are invoked

1. Each time the design is updated.
2. A Design/HelmChart/K8s Manifest/Docker Compose app is imported/uploaded.
3. Ad-hoc invocation from the Actions Center (coming soon).  -->


### How are conflicts resolved?

The engine does not choose between relationships that write different values to the same configuration field of a component. Each evaluation pass can replace the value set by the previous one, so the final value is not guaranteed. Avoid definitions that patch the same field with different values.

{{% alert color="warning" title="Conflict Resolution" %}}
It may happen that certain eval decisions contain results such that two different components create a conflicting relationship with the same component. While this is semantically correct, the visual representation of the relationship in such cases may be undesirable, and you may see relationships and components being redrawn depending upon how the client / Meshery UI visualizes the relationships.
{{% /alert %}}

For an in-depth review, watch this meeting recording.

{{< youtube id="XrLpBVsm6nk" start="453" class="yt-embed-container" >}}

{{% alert color="dark" title="Future Feature" %}}
Policy evaluation in WASM runtime is on roadmap for Meshery v0.8.3.
{{% /alert %}}
