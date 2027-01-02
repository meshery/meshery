---
title: Configuring Meshery Operator, MeshSync, and Broker
categories: [infrastructure]
weight: -4
description: Tune how Meshery deploys and operates Meshery Operator, MeshSync, and Meshery Broker on your clusters - deployment modes, discovery scope, secret handling, service networking, and the behavioral impact of every setting.
---

Every Kubernetes cluster that Meshery manages is served by up to three components: [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}), [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}), and [Meshery Broker]({{< ref "concepts/architecture/broker/index.md" >}}). Their defaults work out of the box, but production clusters routinely need tuning: narrowing discovery scope, keeping Secret contents out of Meshery's database, exposing the Broker across network boundaries, or skipping in-cluster components entirely.

This guide walks through the full configuration surface of all three components: what each setting does, how to change it, its default, and the behavioral impact of changing it. It is written for platform engineers operating real clusters with `kubectl`, `mesheryctl`, and the Meshery UI.

## How the three components fit together

Meshery Server does not watch your clusters directly. It delegates that work:

1. **Meshery Server** establishes a [Connection]({{< ref "concepts/logical/connections/index.md" >}}) to each cluster and, in operator mode, installs Meshery Operator into it.
2. **Meshery Operator** runs in the cluster and reconciles two custom resources: a `Broker` and a `MeshSync`. It turns the `Broker` resource into a NATS StatefulSet and Services, turns the `MeshSync` resource into the MeshSync Deployment, and injects the Broker's address into MeshSync as the `BROKER_URL` environment variable.
3. **MeshSync** discovers the cluster's resources with Kubernetes informers and publishes each discovered object to the Broker on the NATS subject `meshery.meshsync.core`.
4. **Meshery Server** subscribes to the Broker and persists the stream into its database, giving you a continuously refreshed view of the cluster.

One Operator, one MeshSync, and one Broker serve each managed cluster. For architectural depth, see the concept pages for the [Operator]({{< ref "concepts/architecture/operator/index.md" >}}), [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}), and [Broker]({{< ref "concepts/architecture/broker/index.md" >}}); this guide focuses on configuration and its consequences.

## Choosing a deployment mode

The first and most consequential choice is *where MeshSync runs*. Meshery supports two deployment modes per Kubernetes connection:

- **Operator mode** - Meshery Server installs Meshery Operator into the cluster. The Operator deploys the Broker and MeshSync. MeshSync streams events to the Broker, and Meshery Server subscribes to the Broker over NATS.
- **Embedded mode** (the default) - MeshSync runs as a library inside the Meshery Server process. Nothing is installed into the managed cluster, and no Broker is involved: discovery events flow to the server over in-process channels.

### Behavioral impacts of each mode

| Consideration | Operator mode | Embedded mode |
| --- | --- | --- |
| Cluster footprint | Operator, MeshSync, and Broker (NATS) workloads in the `meshery` namespace | None |
| Cluster permissions needed | Enough to install the Operator and its RBAC | Read access via the connection's kubeconfig |
| Transport | NATS, via Meshery Broker | In-process channels inside Meshery Server |
| Network requirement | Meshery Server must be able to reach the Broker endpoint (see [Broker service networking](#broker-service-networking)) | Meshery Server must be able to reach the Kubernetes API server |
| Discovery scope configuration | `MeshSync` custom resource `watch-list` | Built-in default watch list, unless the MeshSync CRD and custom resource exist in the cluster (see [note below](#watch-list-in-embedded-mode)) |
| Resource cost | Paid by the managed cluster | Paid by the Meshery Server host; each embedded connection adds informer caches to the server process |
| Survives Meshery Server restarts | In-cluster discovery keeps running; the server re-subscribes on reconnect | Discovery restarts with the server |

### Where the mode is set, and precedence

The deployment mode is resolved per connection, in this order:

1. **Per-connection override** - `operator.deploymentMode` in the connection's controllers configuration (the `controllers_config` entry in the connection's metadata). Choosing a mode when [importing a cluster]({{< ref "guides/infrastructure-management/registering-a-connection.md#meshsync-deployment-mode" >}}) records an override only if it differs from the mode the connection would otherwise inherit. You can set or change it later from the Connections page (open the connection's action menu and choose **Configure** or **Configure Controllers**). Switching modes redeploys MeshSync accordingly: operator to embedded stops Meshery Server's subscription to the in-cluster Broker and starts the in-server routine, leaving the Operator installed because other connections to the cluster may share it; embedded to operator stops the in-server routine and installs the Operator if the cluster does not have it yet.
2. **Server-wide default** - the deployment mode saved on the **Operator, MeshSync & Broker** tab of **Settings**. Connections without a per-connection override follow it, and saving a new default moves those connections to the new mode.
3. **Recorded mode** - the `meshsync_deployment_mode` entry in the connection's metadata. Meshery writes it when the connection is registered and refreshes it with the mode the connection runs. It applies only when neither layer above sets a mode, which keeps the mode of connections registered before the controllers configuration existed.
4. **Server environment default** - the `MESHSYNC_DEFAULT_DEPLOYMENT_MODE` environment variable on Meshery Server (`operator` or `embedded`). Because every Kubernetes connection gets a recorded mode at registration, changing this variable affects connections registered afterwards, not existing ones; use the Settings default to change existing connections.
5. **Built-in default** - `embedded`.

Additionally, setting `DISABLE_OPERATOR=true` on Meshery Server prevents the server from deploying Meshery Operator to any cluster, regardless of connection settings. Use it for environments where installing cluster components is prohibited.

{{% alert color="info" title="Precedence in one line" %}}
Per-connection override &gt; Settings default &gt; recorded <code>meshsync_deployment_mode</code> &gt; <code>MESHSYNC_DEFAULT_DEPLOYMENT_MODE</code> (server environment) &gt; <code>embedded</code> (built in).
{{% /alert %}}

Two lifecycle behaviors are worth knowing when you change modes or connections:

- **Disconnecting or deleting a connection never uninstalls the Operator** (or the Broker and MeshSync it manages). The Operator is one Helm release per cluster, shared by every connection to that cluster - on this Meshery Server or any other - so one connection leaving does not remove it from the rest. Uninstalling is an explicit, cluster-wide request; see [One Operator per cluster]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#one-operator-per-cluster-shared-by-every-connection" >}}). Your workloads are never touched, and a disconnected connection's discovered inventory is retained in Meshery's database.
- **Deleting a connection flushes its discovered inventory**, and only when it is the last connection referencing that cluster - multiple kubeconfig contexts pointing at the same cluster are refcounted.

## Configuring Meshery Operator

Meshery Operator itself has little to configure by design: it is a controller whose job is to reconcile the `Broker` and `MeshSync` custom resources described below.

| Setting | Mechanism | Default | Behavioral impact |
| --- | --- | --- | --- |
| Deploy or do not deploy | Per-connection deployment mode; the GraphQL `changeOperatorStatus` mutation; `DISABLE_OPERATOR=true` on the server | Deployed once per cluster when any connection to it uses operator mode | Without the Operator, no Broker or MeshSync runs in-cluster; embedded mode (or no discovery) applies. Uninstalling affects every connection to the cluster |
| Operator version | Tracks the Meshery Server release via the `meshery-operator` Helm chart, or `operator.version` on the connection | The published chart for your server release | Upgrading Meshery Server upgrades the Operator; manual operator upgrades on server-managed clusters are reverted by the server's reconciliation |
| Namespace | Fixed | `meshery` | Operator, Broker, and MeshSync objects live in the `meshery` namespace |

Meshery Server installs the Operator from the `meshery-operator` Helm chart at [meshery.io/charts](https://meshery.io/charts), always at a version the repository publishes. To upgrade the Operator, upgrade Meshery Server; for how the version is chosen, when it is substituted, and how to pin one yourself, see [How Meshery Server manages Meshery Operator]({{< ref "installation/upgrades/index.md#how-meshery-server-manages-meshery-operator" >}}).

`operator.version` is the one setting here that is refused rather than corrected. Meshery may substitute the version it derived from its own release - that value is a guess, and correcting it is better than failing the deployment - but a version *you* set is deployed exactly as written or not at all. Naming an unpublished version, or a moving tag such as `stable-latest`, fails the deployment with the reason on the Operator status card and in the connection's diagnostics, so a wrong pin is something you find out about rather than something that silently runs a different chart. That deliberateness cuts both ways. The minimum-version floor applies only to the derived default, so a pin below `v1.0.51` is installed exactly as asked - and every published chart checked below that boundary renders a `kube-rbac-proxy` sidecar and sets no `ENABLE_WEBHOOKS`, leaving the Operator Pod unable to become ready (see [Meshery Operator will not start]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md#meshery-operator-will-not-start-imagepullbackoff-and-a-missing-webhook-certificate" >}})). Meshery does not second-guess a pin you set on purpose, which makes choosing a deployable chart yours to get right.

You can also uninstall or reinstall the Operator on a cluster without disconnecting it, through the GraphQL `changeOperatorStatus` mutation. Uninstalling removes it for every connection to that cluster, and Meshery names the other connections on the same server that were using it in a warning event. `kubectl` shows you what the Operator has deployed and which Operator image is actually running:

```bash
kubectl -n meshery get deploy meshery-operator
kubectl -n meshery get brokers,meshsyncs

kubectl -n meshery get deploy meshery-operator \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'
```

## Configuring MeshSync

MeshSync's configuration spans three mechanisms: fields on the `MeshSync` custom resource, environment variables on the MeshSync Deployment, and CLI flags. The table below is the complete surface as of current releases; the sections that follow explain each in detail.

| Setting | Mechanism | Default | Takes effect |
| --- | --- | --- | --- |
| Watched resource types and event types | `MeshSync` CR `spec.watch-list` (`whitelist` or `blacklist`) | Built-in watch list of common resource types | Live or after a restart; see [when watch-list changes apply](#when-watch-list-changes-apply) |
| [Discovery depth](#choosing-discovery-depth) per resource type (requires a release newer than v1.0.3) | `MeshSync` CR `spec.watch-list.data.tier-config` (`depth`) | `full` | Same as the watch-list |
| Namespaces included in output | `--outputNamespaces` CLI flag | All namespaces | Rollout (args change restarts pods) |
| Resource types included in output | `--outputResources` CLI flag | All watched types | Rollout (args change restarts pods) |
| Secret value redaction | `MESHSYNC_REDACT_SECRETS` env var | Off | Rollout (env change restarts pods) |
| Broker content deduplication | `MESHSYNC_BROKER_CONTENT_DEDUP` env var | Off | Rollout (env change restarts pods) |
| Log verbosity | `DEBUG` env var | Info level | Rollout (env change restarts pods) |
| Image version | `MeshSync` CR `spec.version` | `1.0.3` - the pinned MeshSync release the Operator ships with | Operator rolls the Deployment |
| Replica count | `MeshSync` CR `spec.size` (1-10) | `1` | Operator scales the Deployment |
| Broker to publish to | `MeshSync` CR `spec.broker.native` or `spec.broker.custom.url` | The cluster's `meshery-broker` | Operator re-reconciles `BROKER_URL` |

{{% alert color="dark" title="Discovery is read-only; exec and log streaming are not" %}}
MeshSync's discovery never creates, modifies, or deletes anything in your cluster - it only lists and watches. Two <em>on-request</em> operations served over the Broker go further: pod log streaming (reads <code>pods/log</code>) and interactive exec sessions (opens a shell in a target container via <code>pods/exec</code>). These power Meshery's log viewer and interactive terminal, run only when a client requests them, and are never part of discovery (file/snapshot mode does not start them at all). In operator mode MeshSync reads through the chart's read-only <code>meshery-meshsync-role</code>, which grants <code>get</code> on <code>pods/log</code> but not <code>create</code> on <code>pods/exec</code>; add that rule with the chart value <code>meshsync.rbac.extraRules</code> to enable the terminal.
{{% /alert %}}

### Scoping discovery with the watch-list

The watch-list is MeshSync's primary discovery-scope control. It lives on the `MeshSync` custom resource (`meshery-meshsync` in the `meshery` namespace) under `spec.watch-list`, and it is read by the MeshSync agent itself. Note that the Operator deploys MeshSync but does not act on the watch-list; the agent reads its own custom resource. Whether a change applies live or needs a restart depends on the MeshSync version and setup; see [when watch-list changes apply](#when-watch-list-changes-apply).

MeshSync v1.0.3 always reads `meshery/meshery-meshsync`. A standalone Helm release in another namespace or with a different MeshSync resource name can publish to a working Broker without creating that fixed resource. A watch-list on the release's own resource does not configure the agent in this case. If the fixed resource is absent, the agent uses its built-in list, which includes Secrets.

The watch-list holds one of two lists:

- **`whitelist`** - includes the listed resource and event types. See the [MeshSync CRD reference]({{< relref "reference/meshery-operator-crds.md#meshsync-crd-properties" >}}) for the field format and Helm syntax.
- **`blacklist`** - a JSON array of resource-type strings to exclude from MeshSync's default watch list. Everything else in the default list is watched.

Resource types are identified as `<plural>.<version>.<group>`; core-group resources end with a trailing dot (for example, `pods.v1.` or `deployments.v1.apps`). Event types are `ADDED`, `MODIFIED`, and `DELETED`. MeshSync releases that include [meshery/meshsync#881](https://github.com/meshery/meshsync/pull/881) ignore spaces around an event name and log a warning for any other unrecognized event-type value, which never matches an event. Older releases compare the value exactly as written.

To exclude noisy or uninteresting types, blacklist them:

```bash
kubectl -n meshery edit meshsync meshery-meshsync
```

```yaml
spec:
  watch-list:
    data:
      blacklist: '["events.v1.events.k8s.io","replicasets.v1.apps"]'
```

To watch only a specific set of types (and only specific events per type), use a whitelist instead:

```yaml
spec:
  watch-list:
    data:
      whitelist: '[{"Resource":"namespaces.v1.","Events":["ADDED","MODIFIED","DELETED"]},{"Resource":"deployments.v1.apps","Events":["ADDED","MODIFIED","DELETED"]},{"Resource":"pods.v1.","Events":["MODIFIED"]}]'
```

<a id="when-watch-list-changes-apply"></a>
**When watch-list changes apply.** MeshSync v1.0.3 and earlier need a restart for every change. Newer releases apply direct edits to the `MeshSync` resource live, if:

- the resource existed when MeshSync started. If you create it later, restart MeshSync once.
- MeshSync is allowed to `watch` the resource, not only `get` it. The Operator's role allows this. In embedded mode, check the connection's kubeconfig identity.

Saving a changed watch-list in Meshery UI restarts an in-cluster MeshSync on any version.

In embedded mode, restart MeshSync by restarting Meshery Server. For an in-cluster MeshSync, restart its Deployment. Set `release_ns` and `meshsync` to the namespace and name of the MeshSync resource that owns the Deployment:

```bash
release_ns=observability
meshsync=meshery-meshsync
kubectl -n "$release_ns" rollout restart "deploy/$meshsync"
```

Behavioral details worth knowing:

- **Fill in only one list.** Two populated lists, two empty lists (`'[]'`), and malformed JSON are configuration errors. Leaving out both lists, or leaving both blank, is also an error in MeshSync v1.0.3 and earlier; newer releases use the built-in list instead. With both lists populated, MeshSync v1.0.3 logs a conflict on startup and can fail to initialize discovery with `gvr not found` even when the Deployment becomes ready. Correct the watch-list, restart the running Deployment, and verify event delivery to its Broker.
- **Releases after v1.0.3 wait when the watch-list is invalid at startup.** If both lists have entries or the JSON is malformed, MeshSync logs the error, sends nothing, and reads the custom resource again at intervals of up to about 30 seconds. `/readyz` fails until you correct the watch-list. MeshSync then starts without a restart. If a list is `[]` and the other has no entries, MeshSync does not wait and uses its built-in list, which includes Secrets.
- **An explicit whitelist is authoritative.** If a whitelist matches nothing, MeshSync watches nothing; it does not silently fall back to defaults.
- **Custom resources are handled dynamically.** Independent of the watch-list, MeshSync watches the cluster's CustomResourceDefinitions and rebuilds its discovery pipeline when a CRD is added or removed, so newly installed CRD-backed resource types begin to be tracked without a restart.
- **The default watch list covers common types** such as namespaces, pods, deployments, services, nodes, secrets, configmaps, persistent volumes, and more. When no `meshery-meshsync` custom resource exists at all (standalone and typical embedded-mode runs), MeshSync uses this built-in default list.
- **Secrets are watched by default** in every configuration path. See [Redacting Secret contents](#redacting-secret-contents).

<a id="watch-list-in-embedded-mode"></a>
{{% alert color="info" title="Watch-list in embedded mode" %}}
In embedded mode against a cluster that has never run Meshery Operator, the MeshSync custom resource and its CRD are absent, so MeshSync uses its built-in default watch list. To customize discovery scope for an embedded-mode connection, install the MeshSync CRD in the target cluster and create the <code>meshery-meshsync</code> resource in that cluster's <code>meshery</code> namespace. If Meshery Server is already running, restart it afterward so that MeshSync finds the resource. For later changes, see <a href="#when-watch-list-changes-apply">when watch-list changes apply</a>.
{{% /alert %}}

### Choosing discovery depth

By default, MeshSync fetches whole objects. For a resource type set to `shallow`, it asks the Kubernetes API server for metadata only: name, namespace, labels, annotations, and owner references. The API server leaves out the `spec`, `status`, and `data` of those objects. The `kubectl.kubernetes.io/last-applied-configuration` annotation can still contain a copy of them, so MeshSync removes that annotation before it stores or publishes the object. Use `shallow` for types with many or large objects, such as ConfigMaps, or to keep Secret values out of Meshery while still discovering that the Secrets exist.

{{% alert color="info" title="Requires a MeshSync release newer than v1.0.3" %}}
MeshSync v1.0.3 and earlier ignore <code>tier-config</code> and fetch every watched type in full. In embedded mode, the MeshSync version is the one built into Meshery Server.
{{% /alert %}}

Set `depth` in the `tier-config` key, next to the whitelist. Like the whitelist, its value is a string that holds JSON:

```yaml
spec:
  watch-list:
    data:
      whitelist: '[{"Resource":"configmaps.v1.","Events":["ADDED","MODIFIED","DELETED"]},{"Resource":"secrets.v1.","Events":["ADDED","MODIFIED","DELETED"]},{"Resource":"deployments.v1.apps","Events":["ADDED","MODIFIED","DELETED"]}]'
      tier-config: '{"mode":"whitelist-blacklist","depth":{"configmaps.v1.":"shallow","secrets.v1.":"shallow"}}'
```

Here, ConfigMaps and Secrets are discovered as metadata only, and Deployments are still fetched in full.

- **Include `mode`.** `whitelist-blacklist` leaves the rest of discovery as it is. Without `mode`, MeshSync uses `tiered`, which also changes how it discovers the custom resources of known infrastructure, such as Istio.
- **Each value is `full` or `shallow`.** Types you don't list stay `full`.
- **Most standard Kubernetes types can be `shallow`.** Pods, Services, CustomResourceDefinitions, and custom resources can't; they always stay `full`. Write each type exactly as it appears in MeshSync's [default watch list](https://github.com/meshery/meshsync/blob/master/internal/config/default_config.go), including the version and group. For example, use `events.v1.events.k8s.io`, not `events.v1.`. Setting any other type to `shallow` is an error, and one error makes MeshSync ignore the whole `tier-config` at startup.
- **`shallow` applies only to types in the whitelist,** or in the built-in list if you leave out both the whitelist and the blacklist. For any other type, or with a blacklist, MeshSync logs a warning and ignores the entry.
- **Other annotations still reach Meshery.** Before you make a type `shallow`, check what your tools store in its annotations.
- **Data that Meshery already stored is not removed** when you change a type from `full` to `shallow`.
- **Meshery UI doesn't show this setting.** Saving a watch-list there leaves `tier-config` in place, but `shallow` still applies only to types in the saved whitelist.

Changes to `depth` follow the same rules as other watch-list changes; see [when watch-list changes apply](#when-watch-list-changes-apply). If a `tier-config` that sets `depth` has an error, the result depends on when MeshSync reads it:

| When | What MeshSync does |
| --- | --- |
| While running | Logs an error and keeps the configuration already in use |
| At startup | Logs an error, keeps the whitelist or blacklist, and ignores `tier-config`, so **every watched type is fetched in full** |

In both cases, correct the `tier-config`; the fix then applies like any other watch-list change. After a change, check the log for errors:

```bash
kubectl -n meshery logs deploy/meshery-meshsync | grep -iE 'depth|tier-config'
```

In embedded mode, check Meshery Server's log instead.

If Secret values must never reach Meshery, even after a configuration mistake, [exclude Secrets from discovery](#redacting-secret-contents) instead of making them `shallow`.

### Filtering output by namespace or resource type

Two CLI flags narrow what MeshSync emits, and they behave differently:

- `--outputResources` - a comma-separated list of resource types to include (for example, `pod,deployment,service`). Matching is case-insensitive, and singular or plural forms both match. This filter is applied *before informers are registered*: excluded resource types are never watched at all, so it reduces API server watch load and MeshSync memory as well as publish volume. Functionally it is a flag-based counterpart to a watch-list whitelist.
- `--outputNamespaces` - a comma-separated list of namespaces to include (for example, `default,production`). Namespace matching is case-sensitive. This is a *publish-time* filter: informers still watch all namespaces, and events from other namespaces are dropped just before writing. Note that when this filter is set, cluster-scoped resources (nodes, namespaces, persistent volumes, and so on) are also filtered out of the output, because they belong to no namespace in the list.

These flags are most commonly used with MeshSync's file output mode and the [`kubectl meshsync snapshot`]({{< ref "extensions/extensions/kubectl-meshsync-snapshot/index.md" >}}) plugin. To set a filter directly on a MeshSync Deployment you manage, substitute the running Deployment's namespace and name:

```bash
release_ns=observability
meshsync=meshery-meshsync
kubectl -n "$release_ns" edit "deploy/$meshsync"
```

Under `spec.template.spec.containers`, find the container running MeshSync. Add the filter as one entry in its `args` list, creating the list if needed. For example, use `--outputResources=configmap,pod` to allow only ConfigMaps and Pods, or `--outputNamespaces=default,production` to filter by namespace. If the flag is already present, replace it, including its value if specified as a separate argument. Keep one entry for the flag you are setting and preserve all other arguments. Save the same change in any deployment configuration you manage, and wait for the updated pods with `kubectl -n "$release_ns" rollout status "deploy/$meshsync"`.

{{% alert color="dark" title="The Operator owns the MeshSync Deployment" %}}
Meshery Operator reconciles the MeshSync Deployment with Server-Side Apply. Fields the Operator manages (image, command, resources, probes) are converged back to the declared state of the <code>MeshSync</code> custom resource, so do not hand-edit those. Fields the Operator does not manage, such as extra environment variables and container args, persist across reconciliation. Prefer expressing intent through the custom resource wherever a field exists for it.
{{% /alert %}}

### Redacting Secret contents

MeshSync watches `secrets.v1.` by default, and Secret objects are published to the Broker and persisted in Meshery's database with their payloads intact. For embedded connections, use a kubeconfig identity without permission to get, list, or watch Secrets. The following procedures apply to operator-managed MeshSync Deployments.

1. **Exclude Secrets from discovery.** First check for the [fixed watch-list resource](#scoping-discovery-with-the-watch-list) with `kubectl -n meshery get meshsync meshery-meshsync`. For a standalone Helm installation, if that command returns `NotFound` or reports that the MeshSync resource type is absent, configure the running MeshSync container with a nonempty [resource allowlist](#filtering-output-by-namespace-or-resource-type). For example, `--outputResources=configmap,pod` allows ConfigMaps and Pods. Include every resource type you intend to discover and omit Secrets. Run the Broker verification below after the rollout.

   If Meshery Server manages the watch-list, save a nonempty whitelist of approved non-Secret types and events in [Meshery's controller configuration](#configuring-from-meshery-ui). Set it in the server-wide defaults for connections that inherit the watch-list and in the connection settings for any that override it. Check that the effective `meshsync.watchList` for every connection that manages the same publisher excludes Secrets, including for disconnected connections. Saving connection settings, reconnecting, or reapplying server-wide defaults can write that connection's watch-list to the shared custom resource and restart the same Deployment. The server skips the watch-list update if the fixed resource is absent. When the resource exists, check it after a reapply with `kubectl -n meshery get meshsync meshery-meshsync -o yaml` and confirm the live `spec.watch-list.data` has the intended nonempty whitelist and an empty or absent blacklist. Wait for the running Deployment's rollout and verify event delivery on its Broker as described below.

   If you manage the fixed resource directly, remove `secrets.v1.` from the existing whitelist on `meshery/meshery-meshsync`. If that was its only entry, populate the whitelist with the non-Secret resource types and events you intend to discover. Use a populated whitelist of those types and events if you are switching from a blacklist, and clear the blacklist in the same edit. On MeshSync v1.0.3, a blacklist containing only `secrets.v1.` can stall discovery with `gvr not found` even when the Deployment becomes ready. Before applying the edit, save the proposed whitelist value (the JSON array inside the YAML string) as `whitelist.json` and run `jq -es 'length == 1 and (.[0] | type == "array" and length > 0)' whitelist.json`. Proceed only if it succeeds and the entries list the intended non-Secret resources and events. [Restart the running agent](#scoping-discovery-with-the-watch-list), wait for its rollout, and check its startup logs for watch-list parsing or pipeline initialization errors.

   To verify exclusion, confirm that your event subscription is active on that Deployment's Broker before creating a uniquely named disposable empty Secret and triggering an allowed event on a uniquely named disposable control resource. With the standalone `--outputResources=configmap,pod` example, create a disposable ConfigMap. Create the Secret in a namespace that MeshSync can read and that its namespace filters allow. Use that same namespace for a namespaced control resource. For example, create a ConfigMap if the whitelist allows `ADDED` for `configmaps.v1.`, change an annotation on a disposable Pod if it allows `MODIFIED` for `pods.v1.`, or delete a disposable control object if it allows `DELETED` for that object's type.

   Keep the same subscription active throughout both operations and for an observation period after both succeed. An event for the test Secret means exclusion failed. Otherwise, the check passes only if both operations succeed, the expected control event arrives, and the subscription stays active for the entire window. Treat any other result as inconclusive. Delete any remaining test objects afterward.
2. **Discover Secrets but redact their values**: set `MESHSYNC_REDACT_SECRETS=true` on the MeshSync Deployment. Set `release_ns` and `meshsync` to the namespace and name of that Deployment.

```bash
release_ns=observability
meshsync=meshery-meshsync
kubectl -n "$release_ns" set env "deploy/$meshsync" MESHSYNC_REDACT_SECRETS=true
kubectl -n "$release_ns" rollout status "deploy/$meshsync"
```

With redaction enabled, MeshSync replaces every value in a Secret's `data` and `stringData` fields with the placeholder `[REDACTED]` before publishing. Keys are preserved, so Meshery still shows that a Secret exists and which keys it defines - only the sensitive values are withheld. ConfigMaps are not affected. Redaction is off by default; accepted truthy values are `true` and `1`. Changing an environment variable on the Deployment triggers a rollout automatically. (Requires MeshSync v1.0.2 or newer; older images ignore the variable.)

### Deduplicating Broker traffic

Kubernetes controllers sometimes rewrite objects without meaningful change, and MeshSync republishes on each such event. MeshSync already suppresses updates whose `resourceVersion` has not changed; for clusters where objects churn with identical content under new resource versions, an additional opt-in deduplicator is available:

```bash
kubectl -n meshery set env deploy/meshery-meshsync MESHSYNC_BROKER_CONTENT_DEDUP=true
```

When enabled, MeshSync keeps an in-memory content hash (SHA-256) per resource UID on the broker output path and skips publishing an `ADDED`/`MODIFIED` event whose payload is byte-identical to the last published one. `DELETED` events are always published (and evict the UID from the cache, bounding memory). The full object is always sent when a publish does happen; the wire format never changes to a delta.

It is off by default for a reason: the dedup cache persists across informer resyncs, and a resync is also a recovery path that intentionally republishes everything. With dedup enabled, a recovery resync will not republish objects that have not changed since they were last published. Enable it when reduced Broker and database churn is worth that trade-off. Accepted truthy values follow Go's `strconv.ParseBool` (`true`, `1`, `t`, and so on). (Requires MeshSync v1.0.2 or newer; older images ignore the variable.)

### Debug logging

Set `DEBUG=true` (or `1`) on the MeshSync Deployment to switch from info-level to debug-level logging, including caller information:

```bash
kubectl -n meshery set env deploy/meshery-meshsync DEBUG=true
```

Debug logs show discovery pipeline construction, informer registration per resource type, and broker connectivity attempts - the first place to look when resources are missing from Meshery's view. Remember to unset it afterward (`kubectl -n meshery set env deploy/meshery-meshsync DEBUG-`); debug volume on a busy cluster is substantial.

### Version and replica count

The `MeshSync` custom resource declares the desired MeshSync version and scale:

```yaml
apiVersion: meshery.io/v1alpha1
kind: MeshSync
metadata:
  name: meshery-meshsync
  namespace: meshery
spec:
  version: 1.0.3           # image tag for meshery/meshsync; omit to take the Operator's pinned default
  size: 1                  # replicas, 1-10
  broker:
    native:
      name: meshery-broker
      namespace: meshery
```

- **`spec.version`** maps to the container image `meshery/meshsync:<version>`. Leaving it unset takes the Operator's own pinned default, `1.0.3` - never a moving channel tag. A leading `v` is dropped when the rest of the value parses as a semantic version, so `v1.0.3` and `1.0.3` both resolve to `meshery/meshsync:1.0.3`, while a non-semver value is passed through unchanged. The pull policy follows the tag's mutability, not the field: a moving tag (`latest`, or anything ending in `-latest`) is pulled on every pod start (`imagePullPolicy: Always`) so it tracks its channel, while a pinned tag is pulled only if not already present. Because the default is already pinned, set `spec.version` explicitly when you want a *different* MeshSync version - not to escape a moving tag.
- **`spec.size`** sets Deployment replicas, validated to the range 1-10, defaulting to 1. MeshSync replicas do not coordinate: there is no leader election or work sharding, so every replica watches the entire cluster and publishes its own copy of every event, multiplying API server watch load, Broker traffic, and Meshery Server's ingest and database write load without adding discovery capacity. Keep `size: 1` for normal operation; the [work-queue design](#what-is-coming) is the roadmap direction for scaling discovery throughput.
- **`spec.broker`** selects where MeshSync publishes: `native` points at a `Broker` resource by name and namespace (the Operator resolves its endpoint and injects `BROKER_URL`), while `custom.url` points MeshSync at an externally managed NATS verbatim.

When installing the standalone `meshery-operator` chart, an empty `meshery-meshsync.broker.namespace` uses the release namespace. An upgrade that retains the older value `meshery` continues to look for the Broker in `meshery`. To switch to the release namespace, clear the value with `--set-string meshery-meshsync.broker.namespace=` or explicitly set it to the release namespace. To use an existing Broker elsewhere, set `meshery-meshsync.broker.namespace` to its namespace and `meshery-broker.enabled=false` to avoid creating a second Broker. If the existing Broker has a different name, set `meshery-meshsync.broker.name` to that name. The parent `meshery` chart still bundles the operator 1.0.7 archive with the old default.

The `MeshSync` resource's `status` reports where MeshSync is publishing (`publishing-to`) and reconciliation `conditions`. MeshSync deliberately does not write its running version back into `spec.version`: the spec is your (and the Operator's) declaration of desired state, and the running version is advertised over the Broker instead.

### Health endpoints and probes

Set `release_ns` and `meshsync` in the examples to the running MeshSync Deployment's namespace and name.

MeshSync serves two HTTP endpoints on port `11000` from the moment the process starts:

- `GET /healthz` - liveness. Returns `200` while the process is alive, even before (or without) a Broker connection.
- `GET /readyz` - startup readiness; see below for its semantics.

```bash
release_ns=observability
meshsync=meshery-meshsync
kubectl -n "$release_ns" port-forward "deploy/$meshsync" 11000:11000 &
curl -sS http://127.0.0.1:11000/healthz
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:11000/readyz
```

`/readyz` means "initial Broker connection established", not "currently
connected to the Broker" or "informer caches fully primed". After the initial
connection, NATS reconnects are handled independently. Use the connection's
**Diagnostics** section and MeshSync/Meshery Server logs to check current
Broker connectivity.

The operator-managed Deployment currently ships an exec-based liveness probe (it periodically runs `./meshery-meshsync -h`) and intentionally no readiness probe, since no Kubernetes Service routes traffic to MeshSync. If you run MeshSync under your own management (outside the Operator), wire HTTP probes to port `11000`: `/healthz` for liveness and, if you want Broker-connection state surfaced in pod conditions, `/readyz` for readiness.

The port is fixed at `11000` and is not configurable.

### Broker connectivity at startup

Before opening its NATS connection, MeshSync verifies the Broker is reachable
by polling its HTTP monitoring endpoint,
`http://<broker-host>:8222/connz`, once per second for up to 5 minutes (each
probe times out after 5 seconds). While this initial retry loop runs, `/readyz`
reports `503`. If the Broker never becomes reachable, MeshSync exits with an
error; in operator mode, Kubernetes restarts the pod with backoff, so a Broker
that comes up late is tolerated.

After a successful connection, reconnection is handled by the NATS client automatically (2-second reconnect intervals, up to 60 attempts). None of these timings are configurable.

If MeshSync stays not-ready, check the injected Broker address. For a named native Broker reference, check the referenced Broker's endpoint as well. An omitted Broker namespace uses the MeshSync resource's namespace.

```bash
release_ns=observability
meshsync=meshery-meshsync
kubectl -n "$release_ns" get "deploy/$meshsync" \
  -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="BROKER_URL")].value}{"\n"}'
broker_ns=$(kubectl -n "$release_ns" get meshsync "$meshsync" -o jsonpath='{.spec.broker.native.namespace}')
broker_name=$(kubectl -n "$release_ns" get meshsync "$meshsync" -o jsonpath='{.spec.broker.native.name}')
kubectl -n "${broker_ns:-$release_ns}" get "broker/$broker_name" -o jsonpath='{.status.endpoint}{"\n"}'
```

## Configuring Meshery Broker

Meshery Broker is NATS, deployed by the Operator from the `Broker` custom resource (`meshery-broker` in the `meshery` namespace). Clients authenticate with a token the Operator generates into the `meshery-nats-auth` Secret; MeshSync's `BROKER_URL` receives it automatically.

| Setting | Mechanism | Default | Behavioral impact |
| --- | --- | --- | --- |
| NATS version | `Broker` CR `spec.version` | Bundled NATS release (image `nats:<version>`) | Operator rolls the StatefulSet to the new image |
| Replica count | `Broker` CR `spec.size` (1-10) | `1` | Scales the NATS StatefulSet |
| Service type | `Broker` CR `spec.service.type` | `ClusterIP` | Controls whether the Broker is reachable from outside the cluster |
| Service annotations | `Broker` CR `spec.service.annotations` | None | Cloud load balancer hints, MetalLB pools, internal-LB switches |
| Load balancer class / source ranges | `spec.service.loadBalancerClass`, `spec.service.loadBalancerSourceRanges` | None | LoadBalancer-type only; CRD validation rejects them for other types |
| Advertised external endpoint | `spec.service.externalEndpointOverride` | Derived from the Service | Pins the advertised `host:port` for ingress, gateway, NAT, or air-gapped topologies |

If you install the `meshery-operator` Helm chart yourself, you can set the version and every `spec.service` field at install time as `meshery-broker.version` and `meshery-broker.service.*` (see the [chart README](https://github.com/meshery/meshery/tree/master/install/kubernetes/helm/meshery-operator#broker-exposure)). Fields you leave unset are omitted from the `Broker`, so the Operator defaults and Meshery Server's controllers configuration still apply. Set each field in one place: when both the chart and Meshery Server set it, a Helm 4 upgrade fails on the field-ownership conflict and Helm 3 keeps whichever wrote last. To return to the default exposure, set `meshery-broker.service.type=ClusterIP` in the same upgrade that removes the other `meshery-broker.service.*` values instead of unsetting them all: with Operator 1.0.6, a Helm 4 upgrade that removes the last chart-set `spec.service` field fails with `spec.service ... must be of type object: "null"`. Helm 3, or Helm 4 with `--server-side=false`, is not affected.

### Broker service networking

The Broker's exposure is declarative and **reconfigurable on a live Broker**: change `spec.service`, and the Operator updates the Service in place (no pod restart), re-derives `status.endpoint`, and re-reconciles MeshSync so it reconnects to the new address.

```bash
kubectl -n meshery patch broker meshery-broker --type merge \
  -p '{"spec":{"service":{"type":"NodePort"}}}'
kubectl -n meshery get broker meshery-broker -o jsonpath='{.status.endpoint}{"\n"}'
```

Which type you need follows from where Meshery Server runs relative to the cluster:

- **Meshery Server in the same cluster**: the default `ClusterIP` is correct. The Broker acquires no external address.
- **Meshery Server outside the cluster** (Docker host, a Pod in another cluster, Meshery Cloud): by default Meshery Server reaches a `ClusterIP` Broker through a [managed port-forward]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#managed-port-forward-automatic" >}}) over the Kubernetes API, so no exposure is needed. To connect directly instead (for example with `MESHERY_MANAGED_BROKER_PORTFORWARD=false`), the server must reach the Broker's *external* endpoint: use `NodePort` or `LoadBalancer`, or front the Broker with your own ingress/gateway and pin the advertised address with `spec.service.externalEndpointOverride: <host:port>`.

Service annotations pass load-balancer hints through to your platform - for example, requesting an internal load balancer on AWS, or a MetalLB address pool on bare metal:

```bash
kubectl -n meshery patch broker meshery-broker --type merge \
  -p '{"spec":{"service":{"type":"LoadBalancer","annotations":{"service.beta.kubernetes.io/aws-load-balancer-internal":"true"}}}}'
```

The Operator publishes the resulting addresses on `status.endpoint.internal` (always the in-cluster address and client port `4222`) and `status.endpoint.external` (empty for `ClusterIP`). The full endpoint selection order is documented in the [Operator FAQ]({{< ref "concepts/architecture/operator/index.md#how-does-the-operator-expose-information-about-broker-endpoints" >}}).

{{% alert color="warning" title="Default changed: the Broker is no longer public by default" %}}
Older Meshery Operator releases exposed the Broker as a <code>LoadBalancer</code> Service implicitly. Current releases keep the Broker cluster-internal (<code>ClusterIP</code>) unless <code>spec.service.type</code> requests otherwise. If Meshery Server runs outside the cluster and shows the Broker as unreachable after an upgrade, set <code>spec.service.type</code> to <code>NodePort</code> or <code>LoadBalancer</code>, or set <code>spec.service.externalEndpointOverride</code>.
{{% /alert %}}

Two ports matter: `4222` is the NATS client port that MeshSync and Meshery Server connect to; `8222` is the HTTP monitoring port, which MeshSync probes (`/connz`) before connecting and which the Broker pods use for their own health probes.

### Broker sizing and delivery semantics

Scale the Broker by data volume:

```bash
kubectl -n meshery patch broker meshery-broker --type merge -p '{"spec":{"size":3}}'
```

Messages are held in memory and delivered at-most-once (core NATS): if Meshery Server is disconnected when an event is published, that event is not replayed on reconnect; the state is instead rebuilt by a later resync. Durable, replayable delivery via NATS JetStream is on the [roadmap](#what-is-coming).

## Configuring from Meshery UI

Meshery UI exposes this configuration surface in the connection wizard, on the Connections page, and in **Settings**.

**Deployment mode and diagnostics:**

- **Deployment mode at import** - the connection wizard lets you choose Operator or Embedded per kubeconfig context when [importing a cluster]({{< ref "guides/infrastructure-management/registering-a-connection.md#meshsync-deployment-mode" >}}).
- **Deployment mode per connection** - the Connections table shows each Kubernetes connection's current mode. Open a connection's action menu, choose **Configure**, select the other mode, and **Apply**; Meshery tears down and re-establishes discovery for that connection in the new mode.
- **Diagnostics in Settings** - **Settings** provides ad hoc connectivity tests for the Operator, Broker (NATS), and MeshSync, and database reset/flush actions. Meshery UI has no Operator on/off switch; uninstalling the Operator is the cluster-wide GraphQL request described in [Configuring Meshery Operator](#configuring-meshery-operator).

**Operator, MeshSync & Broker configuration** (added for [meshery/meshery#20487](https://github.com/meshery/meshery/issues/20487)):

- **Server-wide defaults in Settings** - the **Operator, MeshSync & Broker** tab on the Settings page, alongside Overview, Adapters, Registry, and Reset, holds the default configuration applied to every managed cluster that does not override it: deployment mode, Operator version, MeshSync version, replicas, watch-list, output filters, secret redaction, content deduplication, and debug logging, plus Broker version, replicas, and service networking. **Save defaults** stores them and re-applies the configuration to connected Kubernetes clusters.
- **Per-connection overrides on the Connections page** - the **Configure Controllers** action on each Kubernetes connection opens the **Operator, MeshSync & Broker Configuration** modal. Each field can stay on **Inherit** or be overridden, and a chip beside it shows where its value comes from: **Override**, **Server default**, or **Built-in default**. **Save & Apply** stores the override and applies it to that cluster.
- **Precedence and apply behavior** - each field resolves as connection override, else server-wide default, else built-in default (except `LoadBalancer`-only Broker service fields, which are dropped rather than inherited when a connection overrides `broker.service.type` away from `LoadBalancer`); the deployment mode follows the order in [Where the mode is set, and precedence](#where-the-mode-is-set-and-precedence), and `DISABLE_OPERATOR` is still honored. On a connection running in embedded mode, the settings that configure in-cluster objects are shown as inert. Applying a watch-list change restarts MeshSync pods automatically.

The `kubectl` mechanisms in this guide still work, but Meshery writes the settings saved in Meshery UI to the cluster with server-side apply under the `meshery-server` field manager. It re-applies them on the next save, reconnect, or switch to operator mode, replacing a manual `kubectl` edit of the same field.

## Performance tuning for large clusters

On large or busy clusters, tune in this order:

1. **Narrow the watch-list.** This is the biggest lever: it reduces informer count, API server watch load, MeshSync memory, Broker traffic, and database size all at once. Blacklist high-churn types you do not need (`events.v1.events.k8s.io` is a common first cut), or invert to a whitelist of exactly what you care about. For types whose metadata is enough, set their [discovery depth](#choosing-discovery-depth) to `shallow`.
2. **Mind CRD churn.** MeshSync rebuilds its discovery pipeline when a CRD is added or removed - not on every CRD modification - so ordinary controllers that update CRD metadata (for example, cert-manager's CA injector refreshing `caBundle`) do not trigger re-discovery. Installing or uninstalling many CRDs at once, however, causes repeated rebuilds; schedule bulk CRD changes accordingly.
3. **Use the output flags where the watch-list is not available.** `--outputResources` skips informer registration for excluded types entirely, making it a watch-side lever like a whitelist; `--outputNamespaces` trims publish volume (Broker traffic, database size) for namespaced objects while informers keep watching cluster-wide. Both shine in snapshot and standalone runs.
4. **Enable content deduplication** (`MESHSYNC_BROKER_CONTENT_DEDUP=true`) on clusters where controllers rewrite objects without content changes, once you have weighed the [resync trade-off](#deduplicating-broker-traffic).
5. **Let the payload slimming work for you.** MeshSync no longer publishes `metadata.managedFields`, the highest-churn, highest-bulk part of most objects, and suppresses republishes when an object's `resourceVersion` is unchanged. Both are automatic.
6. **Size the components.** The MeshSync container defaults to requests of 500m CPU / 512Mi memory with limits of 4 CPU / 4Gi memory; the initial full-cluster sync is the resource-intensive phase. Scale the Broker (`spec.size`) with event volume. Keep MeshSync at `size: 1` (see [Version and replica count](#version-and-replica-count)).
7. **Place the Broker deliberately.** Keep it `ClusterIP` unless Meshery Server genuinely needs external reachability, and restrict exposure with `loadBalancerSourceRanges` when using a load balancer.

## What applies live, and what needs a restart

| Change | Applies |
| --- | --- |
| `Broker` `spec.service.*` (type, annotations, override) | Live; Service updated in place, endpoint re-derived, MeshSync reconnected |
| `Broker` `spec.size`, `spec.version` | Operator-driven StatefulSet rollout |
| `MeshSync` `spec.version`, `spec.size`, `spec.broker` | Operator-driven Deployment update/rollout |
| `MeshSync` `spec.watch-list` | Edit the [resource the agent reads](#scoping-discovery-with-the-watch-list); see [when watch-list changes apply](#when-watch-list-changes-apply) |
| `MeshSync` [discovery depth](#choosing-discovery-depth) (`tier-config`, releases newer than v1.0.3) | Same as `spec.watch-list` |
| Env vars (`DEBUG`, `MESHSYNC_REDACT_SECRETS`, `MESHSYNC_BROKER_CONTENT_DEDUP`) | Setting them on the Deployment triggers an automatic rollout |
| CRDs added/removed in the cluster | Live; MeshSync rebuilds its pipeline automatically |
| Deployment mode (operator/embedded) | Meshery Server tears down and re-establishes MeshSync for that connection; the cluster's shared Operator stays installed |

## Verifying behavior

For MeshSync with a named native Broker reference, check the running Deployment and the referenced Broker. Use the MeshSync resource's namespace if the Broker reference omits it. Readiness confirms the initial Broker connection. Verify Secret redaction separately.

```bash
# Set the MeshSync resource name and release namespace for your installation.
release_ns=observability
meshsync=meshery-meshsync
broker_ns=$(kubectl -n "$release_ns" get meshsync "$meshsync" -o jsonpath='{.spec.broker.native.namespace}')
broker_name=$(kubectl -n "$release_ns" get meshsync "$meshsync" -o jsonpath='{.spec.broker.native.name}')
kubectl -n "${broker_ns:-$release_ns}" get "broker/$broker_name" -o jsonpath='{.status.conditions}{"\n"}'
kubectl -n "$release_ns" get meshsync "$meshsync" -o jsonpath='{.status.conditions}{"\n"}'

# MeshSync startup readiness (after initial Broker connection)
kubectl -n "$release_ns" port-forward "deploy/$meshsync" 11000:11000 &
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:11000/readyz
```

In Meshery UI, the connection's MeshSync state should read **CONNECTED**; the meanings of each state, and what to do when they diverge, are covered in the [Meshery Operator, MeshSync, Broker Troubleshooting Guide]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md" >}}).

<a id="what-is-coming"></a>
## What is coming

Several discovery and delivery controls are designed but not yet shipped. They are listed here so you can plan; unless noted, none of the knobs below exist in current releases.

- **Tiered, user-configurable discovery** ([meshery/meshsync#577](https://github.com/meshery/meshsync/issues/577)) - replaces flat discovery with a funnel: a cheap broad first pass, deeper inspection of what was found, and infrastructure-specific tiers activated only when the relevant platform is detected. The first part, a per-resource [discovery depth](#choosing-discovery-depth), is available in MeshSync releases newer than v1.0.3, which can also [apply watch-list changes live](#when-watch-list-changes-apply).
- **Rate-limited work queue** ([meshery/meshsync#578](https://github.com/meshery/meshsync/issues/578)) - a bounded queue between informers and the output path, decoupling a slow Broker from event ingestion, coalescing rapid successive updates, and introducing worker-count and queue-size knobs.
- **Durable delivery via NATS JetStream** ([meshery/meshsync#580](https://github.com/meshery/meshsync/issues/580)) - at-least-once, replayable event delivery with configurable stream retention on the `Broker` resource, closing the gap described in [delivery semantics](#broker-sizing-and-delivery-semantics).
- **Periodic reconciliation** ([meshery/meshsync#581](https://github.com/meshery/meshsync/issues/581)) - an optional timer-driven re-list that detects and publishes only genuine drift (including missed deletes), off by default with an enforced minimum interval.

## Related

- [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}), [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}), and [Meshery Broker]({{< ref "concepts/architecture/broker/index.md" >}}) - architecture concepts.
- [Registering a Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}) - importing clusters and choosing the deployment mode.
<!-- The brownfield guide ships in a parallel PR at this agreed permalink. Convert to a
     ref-shortcode link once it exists on master, since an unresolved ref fails the Hugo build. -->
- [Bringing Existing Infrastructure Under Meshery Management](https://docs.meshery.io/guides/infrastructure-management/managing-existing-infrastructure) - discovering and managing brownfield infrastructure.
- [Meshery Operator CRDs reference]({{< ref "reference/meshery-operator-crds.md" >}}) - full `Broker` and `MeshSync` schema reference.
- [Troubleshooting Meshery Operator, MeshSync, and Broker]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md" >}}) - failure scenarios and recovery.
- [`kubectl meshsync snapshot`]({{< ref "extensions/extensions/kubectl-meshsync-snapshot/index.md" >}}) - file-mode cluster snapshots without a Broker.

{{< discuss >}}
