---
title: Upgrading Meshery
display_title: false
categories: [installation]
description: >-
  How Meshery's components version together, and the step-by-step procedure
  for upgrading the CLI, Server, Operator, MeshSync, and Broker on Docker and
  Kubernetes deployments.
weight: 30
aliases:
- /guides/upgrading-meshery/
- /guides/upgrade
---

# Upgrade Guide

Meshery is a composition of components that upgrade in a specific order: the
CLI first, the Server second, and the components on managed clusters - Meshery
Operator, MeshSync, and Broker - **automatically, driven by the Server**. You
do not upgrade the Operator by hand. This page explains how the components
version in relation to one another and walks through the upgrade procedure,
verification, and rollback. For production practices (pinned versions,
upgrade-friendly probes, rollback rehearsal), see the
[Operational Readiness Checklist]({{< ref "installation/production/operational-readiness-checklist.md" >}}).

## Before you begin

- Note your release channel (`stable` for production; `edge` for testing).
- Record current versions so you can verify the upgrade:

```bash
mesheryctl version
kubectl -n meshery get deploy meshery-operator \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'
```

## Upgrading Meshery CLI

Upgrade `mesheryctl` first. `mesheryctl system update` only updates Meshery
container images and manifests, not the CLI binary itself. The Meshery
command-line client is available in different package managers; use the
package manager you installed with.

### Upgrading `mesheryctl` using Homebrew

```bash
brew upgrade mesheryctl
```

### Upgrading `mesheryctl` using Bash

Upgrade `mesheryctl` on Mac or Linux with this script:

```bash
curl -L https://meshery.io/install | DEPLOY_MESHERY=false bash -
```

### Upgrading `mesheryctl` using Scoop

```bash
scoop update mesheryctl
```

## Upgrading Meshery Server, Adapters, and UI

Various components of Meshery will need to be upgraded as new releases become available. Meshery is comprised of a number of components including a server, adapters, UI, and CLI. As an application, Meshery is a composition of different functional components.

<p style="text-align:center">
<a href="./images/upgrading-meshery.svg">
    <img src="./images/upgrading-meshery.svg" alt="Meshery Server, Adapters, UI, and CLI architectural components" style="margin: 1rem;" />
</a><br /><i><small>Figure: Meshery components</small></i>
</p>

Some of the components must be upgraded simultaneously, while others may be upgraded independently. The following table depicts components, their versions, and deployment units (deployment groups).

### Versioning of Meshery Components

<table class="mesherycomponents">
    <tr>
        <th>Components</th>
        <th>Sub-component</th>
        <th>Considering or Updating</th>
    </tr>
    <tr>
        <td class="childcomponent">Meshery Adapters</td>
        <td>Any and All Adapters</td>
        <td>Docker Deployment: Watchtower updates this component in accordance with the user’s release channel subscription.</td>
    </tr>
    <tr>
        <td rowspan="3" class="childcomponent">Meshery Server</td>
        <td>Meshery UI</td>
        <td rowspan="3">Manages lifecycle of Meshery Operator; Adapters, UI, Load Generators, Database.<br /><br />
Docker Deployment: Watchtower updates this component in accordance with the user’s release channel subscription.</td>
    </tr>
    <tr>
        <td>Load Generators</td>
    </tr>
    <tr>
        <td>Database</td>
    </tr>
    <tr>
        <td rowspan="2" class="childcomponent">Meshery Operator</td>
        <td>MeshSync</td>
        <td>Meshery Operator manages the lifecycle of this component and its sub-components.</td>
    </tr>
    <tr>
        <td>Meshery Broker</td>
        <td>Meshery Operator manages the lifecycle of this event bus component.</td>
    </tr>
    <tr>
        <td class="childcomponent">`mesheryctl`</td>
        <td></td>
        <td><code>mesheryctl</code> manages the lifecycle of Meshery Server. <br /><br />
        <ul> 
            <li><code>system start</code> on Docker downloads <code>meshery.yaml</code> again for your context's version, rewrites its services from your context, and pulls newer container images. Pass <code>--skip-update</code> to skip the image pull. On Kubernetes, it installs the <code>meshery</code> and <code>meshery-operator</code> Helm charts for your context's version, or upgrades either release in place if it is already installed (preserving existing Helm values under the context overrides and leaving an already-installed newer <code>meshery-operator</code> release untouched rather than downgrading it).</li>
            <li><code>system restart</code> on Docker also pulls newer container images, unless you pass <code>--skip-update</code>. On Kubernetes, it reapplies the Helm charts, and <code>--skip-update</code> has no effect.</li>
            <li>On Docker, <code>system update</code> downloads <code>meshery.yaml</code> again, writes the services of your context into it, and pulls the new container images. Changes you made to that file by hand are replaced. Pass <code>--skip-reset</code> to keep the existing file and only update its image tags. On Kubernetes, it applies the latest Meshery Helm chart, unless you pass <code>--skip-reset</code>. If Meshery is not running, <code>system update</code> then starts it, which applies the charts even with <code>--skip-reset</code>. It does not update <code>mesheryctl</code> itself.</li>
            <li><code>system reset</code> replaces the current context with the default context, keeping only its platform (the version becomes <code>latest</code>). It then downloads a fresh <code>meshery.yaml</code> and the Meshery Operator manifests on Docker, or the Meshery Server and Operator manifests on Kubernetes.</li>
            <li><code>system context</code> manages <code>config.yaml</code>, which determines the contents of <code>meshery.yaml</code>.</li>
            <li><code>mesheryctl</code> should generally check for the latest release and inform the user.</li>
        </ul>
        </td>
    </tr>
    <tr>
        <td rowspan="2" class="childcomponent"><a style="color:white;" href="{{< ref "reference/extensibility/providers/index.md" >}}">Remote Providers</a></td>
        <td>Meshery Cloud</td>
        <td>Process Extension: Integrators manage the lifecycle of their Remote Providers. The process is unique per provider.</td>
    </tr>
    <tr>
        <td>Meshery Extensions</td>
        <td>Static Extension: Integrators manage the lifecycle of their Meshery Extensions. The process is unique per provider.</td>
    </tr>
</table>

Sub-components deploy as a unit; however, they do not share the same version number.

### Meshery Docker Deployments

Pull the latest images for Meshery Server, Adapters, and UI according to your
release channel, then apply them to the running deployment:

```bash
mesheryctl system update    # pull latest images per your release channel
mesheryctl system restart   # apply them to the running deployment
```

### Meshery Kubernetes Deployments

Upgrade with Helm. Pin an explicit chart version rather than tracking latest,
and use the upgrade-friendly probe values so Server pods are not killed while
reloading capabilities:

```bash
helm repo update meshery
helm upgrade meshery meshery/meshery --namespace meshery \
  --version <target-version> \
  -f values-upgrade.yaml \
  --wait --timeout 10m
```

Keep your copy of
[`values-upgrade.yaml`](https://github.com/meshery/meshery/blob/master/install/kubernetes/helm/meshery/values-upgrade.yaml)
version-controlled alongside your own values. Pass your own values file too, or add
`--reuse-values`. Otherwise Helm resets your other settings to the chart defaults,
which turns off [`persistence`]({{< ref "installation/kubernetes/helm.md#keeping-the-database-in-a-persistent-volume" >}})
if you enabled it.

### Managed-cluster components upgrade themselves

No action is required on managed clusters. When the upgraded Meshery Server
(re)connects to a managed cluster, it re-applies the `meshery-operator` Helm
chart, which refreshes the `Broker` and `MeshSync` CRD schemas and rolls the
Operator, which then reconciles MeshSync and Broker. The next section explains
how the chart version is chosen.

{{% alert title="Do not hand-upgrade the Operator on Server-managed clusters" color="warning" %}}
A manual `helm upgrade` of `meshery-operator` (or a hand-edited image tag) on
a cluster that Meshery Server manages is a stopgap at best: the Server's
reconciliation re-applies the chart version it resolves and will revert your
change. The durable way to get a newer Operator is to upgrade Meshery Server;
to hold one connection at a specific chart version, set `operator.version` on
that connection - see
[Choosing the chart version yourself]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md#choosing-the-chart-version-yourself" >}}).
{{% /alert %}}

## How Meshery Server manages Meshery Operator

Meshery Server owns the lifecycle of Meshery Operator on every managed
cluster. Understanding this relationship explains what upgrades automatically
and what you should - and should not - touch by hand.

**Installation.** When Meshery Server connects to a Kubernetes cluster (in
operator deployment mode), it installs the `meshery-operator` Helm chart from
[meshery.io/charts](https://meshery.io/charts) into the `meshery` namespace.
The chart version it asks for **matches the Meshery Server release version** -
each Server release snapshots the operator chart (and the operator version
pinned inside it) as of that release.

**What actually gets deployed is always a published chart.** The Server reads
the repository's index before installing and never hands Helm a version the
repository does not carry, so two everyday cases are corrected rather than
failed:

- **Not published yet.** Chart publishing trails Server releases, so a current
  Server routinely names a chart that does not exist yet. The newest published
  release is deployed instead.
- **Too old to run.** A Server old enough to name a chart below `v1.0.51`, the
  oldest chart verified to deploy successfully, gets the oldest published chart
  at or above that boundary. Every chart checked below it leaves the Operator
  Pod unable to become ready; the symptoms and the reasoning are in
  [Meshery Operator will not start]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md#meshery-operator-will-not-start-imagepullbackoff-and-a-missing-webhook-certificate" >}}).

Neither substitution is silent: it is reported in the events feed, naming the
version that was deployed and why. Release candidates are never chosen for you.
If the chart repository cannot be reached at all, installation is withheld with
a visible error rather than attempted at an unverified version, while an
already-installed Operator keeps reporting its status and version as usual.

To choose the chart version yourself instead of tracking the Server release,
set `operator.version` on the connection. A version you set is deployed exactly
as written, or refused with a visible error if it names a version the repository
does not publish or a moving tag such as `stable-latest` - it is never
substituted, and the minimum above does not apply to it, so a pin below
`v1.0.51` is installed as asked. See
[Choosing the chart version yourself]({{< ref "guides/troubleshooting/meshery-operator-meshsync.md#choosing-the-chart-version-yourself" >}}).

**Upgrades.** Upgrading Meshery Server is what upgrades the Operator: on
(re)connection, the Server re-applies the operator chart at its own (new)
version. That `helm upgrade` triggers the chart's CRD update Job - a
pre-upgrade hook that server-side-applies the current `Broker` and `MeshSync`
CRD schemas (Helm alone never updates CRDs on upgrade) - and rolls the
Operator Deployment to the operator image pinned in the chart. The Operator
then reconciles MeshSync and the Broker.

**Reconciliation.** The Server periodically re-applies the operator chart if
the Operator is missing or unhealthy. Two practical consequences:

- **Manual operator changes are temporary.** A hand-run
  `helm upgrade meshery-operator --version <x>` or an edited image tag on a
  Server-managed cluster will be reverted to the chart version the Server
  resolves (above) by the next reconciliation. `operator.version` on the
  connection is the durable way to choose a version on a managed cluster;
  standalone/manual operator installs are only durable on clusters that Meshery
  Server does not manage.
- **Operator versions are pinned, not floating.** The operator image is a
  fixed version per chart release (no `stable-latest` drift): an Operator pod
  restart never silently changes the operator version. Upgrades happen only
  when the chart content changes - that is, when you upgrade Meshery Server.

**CRDs persist.** The `brokers.meshery.io` and `meshsyncs.meshery.io` CRDs
(and your `Broker`/`MeshSync` objects) deliberately survive operator
uninstalls and Helm release deletion. Removing them - and with them every
custom resource of those types - is an explicit, manual step:
`kubectl delete crd brokers.meshery.io meshsyncs.meshery.io`.

You can toggle operator deployment per cluster in Meshery UI under
**Settings**, or avoid deploying the operator entirely by choosing MeshSync's
[embedded mode]({{< ref "concepts/architecture/meshsync.md#embedded-mode-default" >}})
for the connection. See
[Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}) for
the architecture.

If the Operator does not come back after an upgrade, its status card carries
the reason - a chart version that could not be resolved surfaces there and in
the connection's Diagnostics rather than disappearing. A failure caused by a
transient chart-repository outage clears on its own: redeploy the Operator from
the connection's actions and the Server re-resolves the version.

## Verifying the upgrade

```bash
# Server and components
mesheryctl system status

# The Meshery Operator image actually running in the cluster
kubectl -n meshery get deploy meshery-operator \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'

# The chart release that installed it (chart version and app version)
helm -n meshery list --filter meshery-operator

# CRDs are current (v1alpha2 storage) and healthy
kubectl get crds brokers.meshery.io meshsyncs.meshery.io

# Broker and MeshSync are reconciled and ready
kubectl -n meshery get brokers,meshsyncs
kubectl -n meshery get statefulset/meshery-nats deployment/meshery-meshsync
```

In Meshery UI, open **Lifecycle → Connections**, check that the Kubernetes
connection's **Status** column is **Connected**, and expand its row. In
**operator mode**, confirm **Operator State** shows **Deployed**,
**MeshSync State** shows **Connected**, and **Broker State** shows
**Connected**. In **embedded mode** (the default), those three fields are hidden when the mode
is recorded on the connection (confirm **Deployment Mode** shows **Embedded**);
if unset on an older connection, they remain visible and **Deployment Mode**
shows **N/a**. Because controller attachment is asynchronous in both modes,
verify a recent cluster change appears in MeshSync (for example via an
authenticated `GET /api/system/meshsync/resources` request with `pageSize=all`
and a URL-encoded `clusterIds=["<kubernetesServerId>"]` query parameter,
checking `resourceVersion` or a newly created object since cached rows carry no
sync timestamp). The `kubernetesServerId` is not the connection ID. Read it from
an authenticated `GET /api/system/kubernetes/contexts` request. That list is
paginated: `page` starts at `0` and `pagesize` (all lowercase) defaults to `10`
on the local provider and, unlike `pageSize` above, does not accept `all`. If
your context isn't listed, raise `pagesize` or filter by context name with
`search`. If `kubernetesServerId` is missing (for example, the cluster was
unreachable when first added) or out of date, use the UID of the cluster's
`kube-system` namespace, which is the same value. Set `--context` to the kubectl
context for that connection's cluster:

```bash
kubectl --context <context-name> get namespace kube-system -o jsonpath='{.metadata.uid}{"\n"}'
```

If startup fails, check the **Notification Center** for events (the
**Diagnostics** section only covers operator mode).

## Rolling back

If you're on revision 3 and you want to get back to 1, keep that number
handy. You'll need it twice. Without it `helm rollback` would take you
back to 2.

```bash
helm history meshery -n meshery
revision=1
helm get manifest meshery -n meshery --revision "$revision"
```

Did you install Istio in between? Say you've since used Meshery to deploy
a VirtualService. Can you find `networking.istio.io` in the Server's
ClusterRole in revision 1? If you can't, have a look at the other rules.
You may well have the old one with `*` for all three of `apiGroups`,
`resources` and `verbs`. That'll let you delete the VirtualService too.

Otherwise you can give the Server permission to delete it ahead of time
with a Role and a RoleBinding in the same namespace. If you've already
rolled back and you're getting a 403, you can still do a `helm upgrade` to
the very version you just rolled back to.

If you enabled
[`persistence`]({{< ref "installation/kubernetes/helm.md#keeping-the-database-in-a-persistent-volume" >}}),
account for connection deletion records **before** you roll back. The PVC is
kept across the rollback, so the older Server opens a database that a newer
version has written to, and `helm rollback` starts that older Server as part
of the rollback. Deleting a connection keeps a deletion record (status
`deleted`, with `deleted_at` set for API deletions) so that rediscovery does
not recreate it, and current Server builds hide that record from listings,
the status summary and operational lookups. An older build reading the same
database may not apply those filters, so it can list the deleted connection
again even though its environment mappings and linked Kubernetes context are
already gone.

Capture the deletion records first, while the current Server is still
running. A graceful shutdown drops the `connections` table altogether, so
after a clean stop there is nothing left to query — the records only survive
in a database copied or backed up while the Server was running, or after an
ungraceful stop. Query the `connections` table in `mesherydb.sql` on the
volume, or in a consistent backup of it (the file sits at the root of the
volume, which the Server pod mounts at `/home/appuser/.meshery/config`
unless `env.USER_DATA_FOLDER` is set), and keep the list it returns. The
database runs in WAL mode, so query the live file in place or take the
backup with SQLite's `.backup` command; copying only `mesherydb.sql` while
the Server runs can miss deletion records still in `mesherydb.sql-wal`:

```bash
sqlite3 mesherydb.sql "SELECT id, name, status, deleted_at FROM connections WHERE deleted_at IS NOT NULL OR status = 'deleted';"
```

Then stop the Server, so nothing serves traffic until the rollback is done,
and wait for its pod to go away. Substitute your Deployment's name if you
set `nameOverride` (`kubectl get deployments --namespace meshery` lists it):

```bash
kubectl scale deployment/meshery --namespace meshery --replicas=0
kubectl rollout status deployment/meshery --namespace meshery --timeout=120s
```

Only then roll back — or straight away, if `persistence` is not enabled.
The rollback reapplies the older release's manifest, which starts the
Server again:

```bash
helm rollback meshery "$revision" -n meshery
```

After the rollback, check the connections you captured: if the older Server
lists or rediscovers any of them, delete them again, and repeat that check
after rediscovery runs, since an older build does not keep a deletion
record to suppress it. Restoring a pre-upgrade backup needs the same care:
it discards deletion decisions made after the backup was taken, so reapply
the captured list after restoring. Do not simply delete the deletion-record
rows from the database — that removes the records that suppress
rediscovery, so the connections come back.

Rolling back the Server is otherwise low-risk for data: durable state lives
with your Remote Provider, and the local database is a rebuildable cache.
With `persistence` enabled the older Server opens a database that a newer
version has written to, which may not work, so back up the volume before
you upgrade. Two more notes:

- The Operator follows the Server: after a rollback, the Server re-applies the
  operator chart it resolves for the rolled-back release. Rolling back far
  enough that the Server would name a chart older than the minimum deployable
  version normally still lands a working Operator - the Server raises that
  derived request to the oldest published chart at or above the minimum and
  says so in the events feed. An explicit `operator.version` on a connection is
  never raised, so a pin below the minimum survives the rollback unchanged.
- CRD schemas are not rolled back by `helm rollback` directly. When the
  rolled-back Server reconnects to managed clusters, it re-applies the older
  operator chart as a Helm upgrade, and that chart's CRD update Job re-applies
  the older schemas. Stored objects remain readable throughout, because served
  versions stay identical across current schema revisions.

{{< related-discussions tag="meshery" >}}
