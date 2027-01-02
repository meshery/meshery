---
title: Registering a Connection
aliases:
- /guides/infrastructure-management/connection-wizard
- /guides/infrastructure-management/infrastructure-discovery
- /connection-wizard
categories: [infrastructure]
weight: -5
description: Use the Connection Wizard to create and update Connections - Kubernetes clusters, Grafana, Prometheus, and more - in your Meshery deployment.
---

A [Connection]({{< ref "concepts/logical/connections/index.md" >}}) is how Meshery tracks and manages a resource - a Kubernetes cluster, a Grafana instance, a Prometheus server, and [many more]({{< ref "extensions/models/_index.md" >}}). The **Connection Wizard** is the guided, in-UI way to register a new Connection or reconfigure an existing one, without hand-editing YAML or memorizing API payloads.

This guide covers creating and updating Connections with the wizard. For what a Connection _is_, the states it moves through, and how it is managed over time, see the canonical references:

- [Connections]({{< ref "concepts/logical/connections/index.md" >}}) - what Connections are and their full state lifecycle.
- [Credentials]({{< ref "concepts/logical/credentials.md" >}}) - how Meshery authenticates to a Connection.
- [Managing Connections]({{< ref "guides/infrastructure-management/lifecycle-management/index.md" >}}) - operating Connections after they are registered.

{{% alert color="info" title="Discovered vs. manually registered Connections" %}}
Meshery learns about Connections two ways. **Managed** Connections (for example, the resources inside a Kubernetes cluster) are auto-discovered by [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) and arrive already in the [Discovered]({{< ref "concepts/logical/connections/index.md#state-discovered" >}}) state. **Unmanaged** Connections (for example, a standalone Grafana or Prometheus) are added by you. The Connection Wizard is how you do the latter - and how you bring a Kubernetes cluster under management in the first place.
{{% /alert %}}

## Before you begin

- A running Meshery deployment. See the [Quick Start]({{< ref "installation/quick-start/index.md" >}}) if you do not have one yet.
- Permission to add Connections. The wizard is permission-gated: adding a Kubernetes cluster requires the **add cluster** permission, and other Connection kinds require the **connect metrics** permission. If you lack both, the **Create Connection** button is disabled. See [Roles and Permissions]({{< ref "reference/extensibility/authorization/index.md" >}}).
- For an authenticated Connection (most Grafana/Prometheus instances), the access token or credential you intend to use. You can paste it during the wizard or reuse an existing [Credential]({{< ref "concepts/logical/credentials.md" >}}).

## Launching the Connection Wizard

1. Open the **Connections** page in Meshery (**Lifecycle → Connections**).
2. Click **Create Connection**.

The wizard opens as a modal. The set of Connection kinds you can create is driven by the [connection definitions]({{< ref "project/contributing/models/connections" >}}) registered in your Meshery Server's [Registry]({{< ref "concepts/logical/registry.md" >}}). Out of the box this includes **Kubernetes**, **Grafana**, **Prometheus**, **Artifact Hub**, **GitHub**, and **Helm Repository**; your deployment may offer more. Because the list is registry-driven, the wizard surfaces each kind - its name, description, icon, and its Configure and Credential fields - straight from the definition, so no kind is hard-coded into the UI. If a kind you need is missing, a contributor can add it - see [Contributing a Connection]({{< ref "project/contributing/models/connections" >}}).

## Creating a Connection

Most Connections follow the same generic flow. Each step is rendered from the connection definition itself, so the exact fields you see depend on the kind you choose.

1. **Choose Connection.** Pick the kind of Connection to create (for example, Grafana). Kinds you do not have permission to add are shown but cannot be selected.
2. **Configure Connection.** Fill in the Connection's details - typically the endpoint URL and an optional friendly name. Required fields are validated before you can continue. For a Grafana Connection, for instance, you supply the Grafana endpoint (e.g. `http://grafana.example:3000`).
3. **Associate Credential.** Provide the secret Meshery will use to authenticate. You can either:
   - **Reuse an existing credential** - the list is filtered to credentials that match the Connection's kind, or
   - **Create a new credential** - enter the token, API key, or `username:password` and give it a name (it defaults to the Connection's name).

   You may also choose to **skip credential verification**, which moves the Connection to **Connected** without probing reachability - useful when the target is not reachable yet. This step is omitted entirely for kinds that do not define a credential (and for Kubernetes, whose kubeconfig _is_ its credential - see below).
4. **Review & Create.** Confirm the summary and click **Create Connection**. Meshery registers the Connection and immediately attempts to connect to it.
5. **Done.** On success, the Connection becomes a first-class resource, listed in the [Connections]({{< ref "concepts/logical/connections/index.md" >}}) table and ready to use.

{{% alert color="info" title="What 'Create' actually does" %}}
Creating a Connection performs two transitions in sequence: it **registers** the Connection (recording it and its credential) and then **connects** to it (verifying reachability and beginning management). A reachable Connection lands in the [Connected]({{< ref "concepts/logical/connections/index.md#state-connected" >}}) state, and so does one you skipped verification for, without a check. If Meshery cannot reach it, it remains [Registered]({{< ref "concepts/logical/connections/index.md#state-registered" >}}); correct its details and create it again. You can drive further transitions later from the Connections table.
{{% /alert %}}

### Credentials

Credentials entered in the wizard are persisted as first-class, named [Credentials]({{< ref "concepts/logical/credentials.md" >}}), encrypted at rest, and reusable across other Connections. Meshery never exposes them in logs or API responses. A Kubernetes credential must carry plain data: Meshery rejects (HTTP 400) one that sets an `exec` plugin, an `auth-provider`, or a `certificate-authority`, `client-certificate`, `client-key` or `tokenFile` path, because building a client from it would run a command or read a file on the machine running Meshery Server. This applies to direct connection writes even when the fields match the server's kubeconfig; the exception for server-owned credentials applies only while discovering contexts from that kubeconfig. Embed the data instead (`*-data` fields or a `token`). To learn how Meshery interprets a credential's secret (Basic auth vs. bearer token vs. anonymous), see [Credentials]({{< ref "concepts/logical/credentials.md" >}}) and the [Telemetry authentication note]({{< ref "guides/telemetry/_index.md" >}}).

## Importing a Kubernetes cluster

Kubernetes uses a dedicated flow because a single kubeconfig can describe many clusters and its kubeconfig also serves as its credential.

The Kubernetes flow has four steps: **Choose Connection**, **Import Kubeconfig**, **Review Contexts**, and **Done**.

1. **Choose Connection** → **Kubernetes**.
2. **Import Kubeconfig.** Upload a kubeconfig file. Nothing is saved yet. The kubeconfig must embed its certificates, keys and tokens (`*-data`, `token`); one that names files by path (`certificate-authority`, `client-certificate`, `client-key`, `tokenFile`) is rejected, because the Meshery Server cannot read files from your machine. Create an embedded copy with `kubectl config view --minify --flatten --raw`. Meshery reads the file and tells you which of these it found:
   - A file that cannot be parsed is reported as an error.
   - A valid kubeconfig that lists no contexts says that the file does not contain any contexts.
   - Contexts whose authentication method is unsupported (an exec plugin or an auth-provider, for example), or whose credentials cannot be read, are skipped and listed with the reason. Meshery does not run exec plugins or auth-provider helpers from an imported kubeconfig, because they would execute on the Meshery Server host. This applies only to uploaded files: the kubeconfig Meshery Server reads from its own host (the `KUBECONFIG_FOLDER` directory, `~/.kube` by default) keeps its exec plugins, so a natively run server can still use EKS or GKE exec plugins such as `mesheryctl eks get-token`, `aws eks get-token`, or `gke-gcloud-auth-plugin` from the operator's kubeconfig.
3. **Review Contexts.** Each context that can be imported is marked **Reachable** or **Unreachable**. Choose which clusters to import, rename them if you want, and pick a [MeshSync deployment mode](#meshsync-deployment-mode). The checkbox is labeled: "Connect reachable clusters after import. Unreachable clusters are imported as discovered and can be connected later." When it is checked, reachable clusters are connected after they are imported. Unreachable clusters are still imported and can be connected later. Going back to Import Kubeconfig and continuing with the same file keeps these edits.
4. **Done.** In create mode there is no Back button, so the import is not run a second time by returning to Review Contexts. The result is one of:
   - **Success.** Every selected context was imported and none were errored, ignored, or failed to connect. A green check is shown with the heading "Kubernetes import complete".
   - **Partial.** Some contexts were imported and some were errored, ignored, or failed to connect. The heading is "Kubernetes import completed with issues", and each of those contexts is listed with the reason when one was provided.
   - **Failure.** Nothing was imported. The heading is "Kubernetes import failed", and errored, ignored, or failed-to-connect contexts are listed with their reasons when one was provided.

On `POST /api/integrations/connections/register`, if a Kubernetes context is already linked to a different Connection, Meshery rejects that registration with HTTP `409 Conflict` instead of replacing the existing link or initializing a second state machine. The existing Connection remains intact; re-registering the same Connection is safe and idempotent. Kubeconfig import through the wizard (`addKubernetesConfig` / `SaveK8sContext`) does not perform this ownership conflict check.

Each imported cluster is created as a Kubernetes Connection that [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) keeps in sync. From there, Meshery can deploy and operate workloads, visualize the cluster, and more. See [Managing Connections]({{< ref "guides/infrastructure-management/lifecycle-management/index.md" >}}). If the cluster already runs workloads you did not deploy through Meshery, see [Bringing Existing Infrastructure Under Meshery Management]({{< ref "guides/infrastructure-management/managing-existing-infrastructure.md" >}}) for what to evaluate before importing and how discovery treats pre-existing resources.

{{% alert color="dark" title="Who can access an imported cluster?" %}}
A Kubernetes Connection is owned by the user who imported it and is private until you explicitly share it - by assigning it to an [Environment]({{< ref "concepts/logical/environments.md" >}}) and that environment to a [Workspace]({{< ref "concepts/logical/workspaces.md" >}}). See the sharing FAQ under [Managing Connections]({{< ref "guides/infrastructure-management/lifecycle-management/index.md" >}}).
{{% /alert %}}

### MeshSync deployment mode

When you import or reconfigure a Kubernetes cluster, you choose how [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) - the component that keeps Meshery's view of the cluster's resources up to date - runs:

- **Operator** - installs the [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}) into the cluster. MeshSync runs in-cluster and streams resource changes to Meshery in real time.
- **Embedded** - runs MeshSync from within Meshery Server. Nothing is installed into the cluster; discovery happens out-of-cluster. This is the default.

Switching the mode later makes Meshery redeploy MeshSync accordingly (see [Updating a Connection](#updating-a-connection)). For the behavioral trade-offs between the two modes - cluster footprint, permissions, network requirements, and what each mode gives up - and for every other setting of these components, see [Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}}).

## Connecting a source (Artifact Hub, GitHub)

Some Connections are **sources** - external registries and repositories that Meshery reads from to generate [Models]({{< ref "concepts/logical/models/index.md" >}}) and components, and (for repositories) to import designs kept under version control. They follow the same generic flow described above; only their fields differ.

### Artifact Hub

Register an [Artifact Hub](https://artifacthub.io) instance to source Helm charts and other CNCF artifacts, then generate Meshery models and components from the CRDs they carry.

- **Configure Connection.** Supply the **Artifact Hub Endpoint** - the base URL of the instance (for example `https://artifacthub.io`). Point this at your own deployment to source from a self-hosted Artifact Hub. An optional friendly **Connection Name** is also accepted.
- **Associate Credential.** Artifact Hub's public API needs no authentication - leave both credential fields empty to use it. To raise your rate limit or reach private content, provide an **API Key ID** _and_ its **API Key Secret**. The two are paired: supply both or neither.

### GitHub

Register a [GitHub](https://github.com) repository to generate models and components from the Kubernetes manifests and CRDs it holds, and to import designs stored alongside the code they describe.

- **Configure Connection.** Supply the **Repository URL** Meshery reads from (for example `https://github.com/meshery/meshery`); GitHub Enterprise Server URLs are accepted. Optionally set a **Branch** or tag (leave empty for the repository's default branch) and a friendly **Connection Name**.
- **Associate Credential.** Provide an **Access Token** (a personal access token or GitHub App installation token). It is required for private repositories; for public repositories it is optional and raises the API rate limit.

### Helm Repository

Register a [Helm](https://helm.sh) chart repository to verify that Meshery can reach it and discover the charts it publishes.

- **Configure Connection.** Supply the repository's base **URL** (for example, `https://charts.example.com`) and an optional **Connection Name**. Meshery requests the repository's `index.yaml`; the URL must use HTTP or HTTPS.
- **Associate Credential.** Leave the credential empty for a public repository. For an authenticated repository, provide `username:password` for Basic authentication or a bearer token.

When a Helm Repository connection is checked, Meshery parses `index.yaml`, discovers its sorted chart names, and moves the connection to **Connected** when the check succeeds. An unreachable repository, an unsuccessful HTTP response, an invalid index, or an index without an `entries` field leaves the connection unconnected. The index is limited to 16 MiB.

Artifact Hub and GitHub connections do not probe their source when they connect, so those sources move to **Connected** whether or not you skip credential verification. Once connected, their packages or manifests become available for [model and component generation]({{< ref "guides/configuration-management/importing-models/index.md" >}}).

## Updating a Connection

The wizard also reconfigures an already-registered Connection. From the [Connections]({{< ref "concepts/logical/connections/index.md" >}}) table, open a Connection's action menu and choose **Configure**. The wizard opens in configure mode and presents only the post-registration steps relevant to that kind.

For a Kubernetes Connection, this is where you change the [MeshSync deployment mode](#meshsync-deployment-mode). Selecting a different mode and clicking **Apply** makes Meshery tear down MeshSync for that connection and set it up again in the newly selected mode (Operator or Embedded). Moving to Embedded leaves the cluster's Meshery Operator installed, since other connections to the cluster may share it.

{{% alert color="info" title="Changing a Connection's state" %}}
Configuring a Connection is distinct from transitioning its **state** (Connected, Ignored, Disconnected, and so on). State transitions - and the rules governing which are allowed - are driven by the connection definition and performed from the status control on the Connections table. See [States and the Lifecycle of Connections]({{< ref "concepts/logical/connections/index.md#states-and-the-lifecycle-of-connections" >}}).
{{% /alert %}}

## Using Connections for Telemetry

Grafana and Prometheus Connections you register with the wizard power Meshery's [Telemetry]({{< ref "guides/telemetry/_index.md" >}}) views. Once such a Connection reaches the **Connected** state, you can use it in Telemetry to:

- Browse and render your existing dashboards - see [Grafana Dashboards]({{< ref "guides/telemetry/grafana-dashboards.md" >}}).
- Explore metrics and save PromQL panels - see [Prometheus Metrics]({{< ref "guides/telemetry/prometheus-metrics.md" >}}).

## Registering Connections from the CLI

`mesheryctl connection create --type <type>` builds a kubeconfig and, when supported, attempts to register one context with Meshery. It prompts for the cluster details it needs. For example, run `mesheryctl connection create --type minikube`.

For `aks`, `mesheryctl` uses `az`. For `gke`, it creates a service account through the current `kubectl` context. For `minikube`, it reads the local kubeconfig. For these three types, `mesheryctl` asks you to choose a context if more than one is available for import.

For `eks`, `mesheryctl` targets only the cluster you name. Both [EKS authentication modes]({{< ref "installation/kubernetes/eks/index.md#local-eks-kubeconfig" >}}) create a local context that uses an exec plugin. Meshery Server skips such contexts in uploaded files. Native mode reports a registration error without uploading the kubeconfig. Legacy mode uploads it for discovery but cannot register the generated context.

**Check which credentials you share.** Before discovery and import, `mesheryctl connection create` and the deprecated `mesheryctl system config` filter the upload copy for every provider. They remove native EKS users, their clusters, all contexts that reference those users or clusters, and credentials used only by those contexts. The filter leaves the local file intact. **The upload can still include unrelated credentials**, even when you select just one context.

The command fails if Meshery Server does not report the selected context as registered or connected, for example because its existing Connection is ignored or disconnected. Check its state with `mesheryctl connection list`. You can also view and delete Connections with [`mesheryctl connection`]({{< ref "reference/mesheryctl/connection/_index.md" >}}).

## Related

- [Connections]({{< ref "concepts/logical/connections/index.md" >}}) - concepts and state lifecycle.
- [Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}}) - tuning the components that keep an imported cluster in sync.
- [Credentials]({{< ref "concepts/logical/credentials.md" >}}) - authentication for Connections.
- [Environments]({{< ref "concepts/logical/environments.md" >}}) and [Workspaces]({{< ref "concepts/logical/workspaces.md" >}}) - grouping and sharing Connections.
- [Managing Connections]({{< ref "guides/infrastructure-management/lifecycle-management/index.md" >}}) - lifecycle operations.
- [Contributing a Connection]({{< ref "project/contributing/models/connections" >}}) - add a new Connection kind to the wizard.

{{< discuss >}}
