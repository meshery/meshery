---
title: Managing Connections
aliases: 
- /tasks/lifecycle-management
- /guides/infrastructure-management/managing-connections
categories: [infrastructure]
description: Find, inspect, transition, reconfigure, and remove the Connections Meshery manages, from Meshery UI or mesheryctl.
---

<a name="lifecycle-management"></a>

Every cluster, metrics server, and source that Meshery manages is a [Connection]({{< ref "concepts/logical/connections/index.md" >}}). After you [register a Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}), use this guide to keep it in the state you want: find it, check its status, change its state, reconfigure it, and remove it when you are done.

[![States of a Kubernetes cluster connection](./images/states-for-kubernetes-cluster-connections.svg)](./images/states-for-kubernetes-cluster-connections.svg)

## Find your Connections

{{< tabpane text=true >}}
{{% tab header="Meshery UI" %}}
Open **Lifecycle → Connections**. The table lists each Connection with its **Name**, **Environments**, **Kind**, **Category**, **Status**, and timestamps. Search by name, or filter the table by kind and status. Click a Kubernetes Connection's row to expand it and see its server, its Operator, MeshSync, and Broker status, and its [Diagnostics]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#diagnostics" >}}).
{{% /tab %}}
{{% tab header="mesheryctl" %}}
```bash
mesheryctl connection list
mesheryctl connection list --kind kubernetes --status connected
mesheryctl connection list --count
mesheryctl connection view <connection-name|connection-id> --output-format json
```

`list` shows 10 Connections per page. Use `--page` and `--pagesize` (maximum 100) to see more. Repeat `--kind` or `--status` to match several values.
{{% /tab %}}
{{< /tabpane >}}

## Change a Connection's state

You need permission to change the state.

{{< tabpane text=true >}}
{{% tab header="Meshery UI" %}}
In **Lifecycle → Connections**, find the Connection by name. The **Status** column shows its current state. Open the menu in that column to see which actions are available for the Connection's kind and state. Before you confirm, check the Connection name and read what the action will do.
{{% /tab %}}
{{% tab header="mesheryctl" %}}
Run [`mesheryctl connection transition`]({{< ref "reference/mesheryctl/connection/transition.md" >}}) without a status to see the statuses the Connection can move to, then run it again with one of them:

```bash
mesheryctl connection transition <connection-name|connection-id>
mesheryctl connection transition <connection-name|connection-id> connected
```

The name must match the Connection's name exactly, including case. If several Connections share it, `mesheryctl` asks you to choose one. The change is sent without asking for confirmation, so check what the status does first.
{{% /tab %}}
{{< /tabpane >}}

For Kubernetes Connections, use the table below to choose an action. With `mesheryctl`, pass the status the action leads to, such as `registered` for **Register**.

| Action | Available from | Effect |
|---|---|---|
| **Register** | Discovered, Ignored | Register the cluster with Meshery or resume registration after ignoring it. |
| **Connect** | Registered, Disconnected | Start or resume managing the cluster. Depending on the MeshSync deployment mode, Meshery may deploy the Operator, MeshSync, and Broker to stream live cluster state. |
| **Disconnect** | Connected | Stop managing the cluster and keep its registration and collected MeshSync data. You can **Connect** again later. |
| **Ignore** | Registered, Connected | Mark the Connection as **Ignored**. If MeshSync is already collecting data, collection continues. To stop it, choose **Disconnect** instead. |
| **Discover** | Not Found | Retry discovery against the Kubernetes API server. |
| **Delete** | Discovered, Connected, Disconnected, Ignored, Not Found | Mark the Connection as **Deleted** and start cleanup. Meshery clears collected MeshSync data in the background only if no other context references the cluster. The cluster stays in place. See [Remove a Connection](#remove-a-connection) to delete the records. |

For example, if a cluster is **Discovered**, choose **Register** first. If it stays **Registered**, choose **Connect**. Meshery can also move a Connection through these [states automatically](#states-and-transitions).

The **Status** filter also lists **Maintenance**, but no current Connection kind offers a transition into it.

For what each state means, see [States and the Lifecycle of Connections]({{< ref "concepts/logical/connections/index.md#states-and-the-lifecycle-of-connections" >}}).

## The lifecycle by integration

Every Connection kind is an integration, and every integration moves through the same states - but the machine that moves it is chosen by kind.

| Integration (kind) | State machine | What moves it |
|---|---|---|
| `kubernetes` | Kubernetes machine (`server/machines/kubernetes`) | Kubeconfig import, status changes, and background discovery. It adds the **Not Found** state, and **Connected** attaches the cluster's Operator, Broker, and MeshSync. |
| `grafana`, `prometheus` | Default machine (`server/machines`) | The [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}), or auto-registration from a Service that MeshSync discovers. **Registered** stores the Connection. The wizard then verifies the stored endpoint and credential before **Connected**, unless you skip verification; auto-registration checks the Service first. |
| `artifacthub`, `github` | Default machine | The [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}). Neither **Registered** nor **Connected** runs a reachability probe. |
| `meshery` | Self-transitioning | Meshery Server's own registration with a remote provider moves itself to a valid state. |

The set of kinds is registry-driven, not hard-coded: a registered connection definition (`models/<model>/<version>/connections/*.json`) surfaces the kind in the wizard and supplies the transition map that the default machine follows. Kubernetes is the one kind with a bespoke machine, because a cluster is both a Connection and the source of the resources MeshSync discovers.

Two flows cut across kinds:

- **Auto-registration.** MeshSync marks a discovered Kubernetes resource that a Connection can be made from - a Grafana or Prometheus `Service`, for example - with a `connection` capability. Meshery queues it and first checks that it can reach the service. A service that Meshery cannot reach is not saved, an existing Connection for it is left as it is, and no error notification is created: make the service reachable, or add it yourself with the Connection Wizard. For a reachable service, Meshery drives a Connection through `Discovered → Registered → Connected`. When a discovered Connection is saved again, its stored metadata is kept: pinned dashboards, and a URL you changed, which is also the URL Meshery checks. A Connection you moved to **Ignored**, **Disconnected**, **Maintenance** or **Deleted** keeps that status when its service is discovered again. After a successful upgrade, Meshery removes its inventory record (`KubernetesResource`) from the Kubernetes inventory. The Service in the cluster is not deleted.
- **Background discovery.** On each request to `/api/system/sync`, Meshery re-runs discovery for connected Kubernetes contexts and re-probes Connections in **Not Found**, subject to the probe interval. A cluster that goes away and comes back can therefore move through the states without a manual reconnect.

The next three sections follow a Kubernetes Connection end to end. The sections after them apply to every kind.

## Kubernetes: registration, discovery, and states

A Kubernetes Connection is both a Connection and the source of the resources MeshSync discovers, so its lifecycle has more moving parts than any other kind: Meshery resolves the cluster's identity, verifies it, registers its components, and attaches the controllers that stream its resources. For the in-cluster components, the MeshSync deployment modes, Broker connectivity, and Diagnostics, see [Kubernetes Connection Lifecycle]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md" >}}).

### Registration flow

1. **Import a kubeconfig.** The [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}) posts it to `POST /api/system/kubernetes`; `mesheryctl connection create --type <type>` builds one for `aks`, `eks`, `gke`, or `minikube`. Meshery parses the file's contexts and rejects credentials that name files or run plugins, because they would run on the Meshery Server host.
2. **Resolve identity per context.** Meshery reads the `kube-system` namespace UID - the cluster's server ID - and the server version. A context whose API server answers is marked **reachable**; one that does not can still be imported as **unreachable**, because reachability only gates the transition to **Connected**.
3. **Persist the Connection.** `SaveK8sContext` persists each selected context as a Connection (a new one in **Discovered**) and returns its current status.
4. **Drive the machine.** The server starts the Connection's machine and sends the event that matches the saved status - `discovery` for **Discovered**, `connect` for **Connected**, `ignore` for **Ignored**, and so on. From **Discovered**, one pass runs the whole chain:
   - **Discovered** resolves the server ID and version again, persists them, then sends `register`.
   - **Registered** pings the API server (`GET /livez`, one-second timeout), registers the cluster's Kubernetes components - its API groups and CRDs - into the [Registry]({{< ref "concepts/logical/registry.md" >}}), then sends `connect`.
   - **Connected** starts attaching the controllers helper, which starts the Operator, Broker, and MeshSync in operator mode, or the in-process MeshSync in embedded mode. Attachment is asynchronous; the Connection can reach Connected while setup is still pending or has failed. Selecting **Connected** directly as a status saves it without running the Registered `/livez` check, and initialization can fail before attachment starts.
5. **Unreachable contexts.** When Meshery can build a client but the API server does not answer, the discovery step fails its server-ID lookup and the Connection moves to **Not Found**, where request-triggered discovery retries it. If Meshery cannot build a client for the context, the machine is not driven and the Connection stays in **Discovered** until a client exists.

```
You / mesheryctl           Meshery Server                  Kubernetes API server
      |                         |                                   |
      |  kubeconfig             |                                   |
      |------------------------>| parse contexts, reject file refs  |
      |                         | server ID + version per context   |
      |                         |---------------------------------->| kube-system, /version
      |                         |                                   |
      |                         | SaveK8sContext -> Discovered      |
      |                         | machine: discovery                |
      |                         |   Discovered: server ID, version  |
      |                         |---------------------------------->|
      |                         |   Registered: ping GET /livez     |
      |                         |---------------------------------->|
      |                         |   register Kubernetes components  |
      |                         |   Connected: attach controllers   |
      |                         |     Operator, Broker, MeshSync    |
      |<------------------------|                                   |
      | Done: connected,        |                                   |
      | registered, ignored,    |                                   |
      | or errored contexts     |                                   |
```

### Discovery and component sync flow

1. **MeshSync is attached to the Connection.** In operator mode MeshSync runs inside the cluster and publishes to the [Broker]({{< ref "concepts/architecture/broker/index.md" >}}); in embedded mode it runs inside Meshery Server and uses an in-memory channel. Meshery keeps a MeshSync data handler for each connected context to consume what MeshSync publishes.
2. **List, then watch.** MeshSync lists every resource type in its watch list and then watches for changes. The initial listing is the snapshot of what already runs in the cluster; the watch keeps it current, including changes made outside Meshery.
3. **Stream into the inventory.** Meshery Server persists the streamed resources into the Meshery Database. They appear in the dashboard and resource views, and are queryable at `GET /api/system/meshsync/resources`.
4. **Upgrade integrable resources to Connections.** A discovered Service that carries a connection capability feeds the registration queue. If Meshery can reach the Service, it drives the Connection through `Discovered → Registered → Connected`; if not, nothing is saved or changed. After a successful upgrade, Meshery removes its inventory record (`KubernetesResource`) for the resource; the Service in the cluster is left untouched.
5. **Keep checking.** On each request to `/api/system/sync`, Meshery resets each connected Connection's machine and sends `discovery` again. A cluster that no longer answers moves to **Not Found**; Connections in **Not Found** are re-probed when `/api/system/sync` runs, subject to the probe interval. Once the cluster answers, they run `discovery → register → connect` back to **Connected**. The interval limits how often a probe runs; it does not schedule probes by itself.

```
MeshSync                    Meshery Server                       Meshery Database
   |                              |                                      |
   | list, then watch             |                                      |
   | every resource type          |                                      |
   |----------------------------->| persist resources                    |
   |                              |------------------------------------->|
   |                              |  GET /api/system/meshsync/resources  |
   |                              |      dashboard, resource views       |
   |                              |                                      |
   | Service with a connection    |                                      |
   | capability                   |                                      |
   |----------------------------->| registration queue                   |
   |                              |   Discovered -> Registered           |
   |                              |               -> Connected           |
   |                              | delete upgraded resource ----------->|
```

### States and transitions

A Kubernetes Connection's state is stored as its **Status**. The [states diagram](./images/states-for-kubernetes-cluster-connections.svg) at the top of this page shows the states; this table says what each one means for a Kubernetes Connection and what puts it there.

| State | Meaning | Entered when |
|---|---|---|
| **Discovered** | The Connection is on record; the cluster has not been verified. | A context is saved on import, or a **Not Found** Connection answers `discovery`. |
| **Registered** | The cluster is reachable and its components are registered; no controllers are attached yet. | The server ID and version resolve. |
| **Connected** | Status saved by a `connect` transition or selected directly. The discovery path runs `/livez` in Registered, but selecting Connected bypasses that check, and controller attachment is asynchronous, so it can be pending or failed. | A `connect` transition runs, or the user saves Connected directly. |
| **Ignored** | The Connection stays on record. Existing MeshSync data handlers keep running. | You set the status to Ignored. |
| **Maintenance** | A Connection status, but not part of the Kubernetes machine. | Nothing: no Kubernetes transition enters it. |
| **Disconnected** | Previously connected; MeshSync data handlers and controllers are torn down, and the cluster's Operator stays installed. | You disconnect the Connection. |
| **Not Found** | A required Kubernetes API check failed (unreachable server, permission error, or failed ping or discovery). | The server-ID lookup, the registration `/livez` ping, or a `/api/system/sync` discovery fails. |
| **Deleted** | Meshery starts disconnecting the cluster. On the local provider, a status change alone leaves the Connection and Kubernetes context records in place. | You choose **Delete**. |

The Kubernetes state machine (`server/machines/kubernetes`) also handles internal events. For example, a failed check can move a Connection to **Not Found**. For the actions you can choose in the UI, see [Change a Connection's state](#change-a-connections-state).

| From | Event | To |
|---|---|---|
| Initial (new or reset machine) | `discovery`, `register`, `connect`, `disconnect`, `ignore`, `not found`, `delete` | The matching state |
| Discovered | `register` | Registered |
| Discovered | `not found` | Not Found |
| Discovered | `delete` | Deleted |
| Registered | `connect` | Connected |
| Registered | `ignore` | Ignored |
| Registered | `not found` | Not Found |
| Registered | `delete` | Deleted |
| Connected | `disconnect` | Disconnected |
| Connected | `ignore` | Ignored |
| Connected | `not found` | Not Found |
| Connected | `delete` | Deleted |
| Ignored | `register` | Registered |
| Ignored | `delete` | Deleted |
| Disconnected | `connect` | Connected |
| Disconnected | `delete` | Deleted |
| Not Found | `discovery` | Discovered |
| Not Found | `delete` | Deleted |
| Deleted | `delete` | Deleted |

Background discovery resets the machine before sending `discovery`, which is why a Connection in any managed status can be re-checked. Setup is eligible only when the fetched status is **Discovered**, **Registered**, **Connected**, or **Not Found**, and background discovery does not clear a locally disconnected lifecycle except when recovering a **Not Found** Connection. On the local provider, the stored status is checked again atomically right before setup begins, preventing setup when a change to **Ignored**, **Disconnected**, **Deleted**, or **Maintenance** lands before that recheck. A disabled status saved after the recheck can still race with asynchronous setup or controller attachment until the queued disconnect/delete handler runs; the terminal conditional status update protects the stored status without undoing attachment, and the remote provider still uses a separate read and PUT so a concurrent status change can be overwritten.

## Reconfigure a Connection

Open the Connection's **Actions** menu:

- **Configure** opens the [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md#updating-a-connection" >}}) in configure mode. For a Kubernetes Connection, this is where you rename it, change its status, switch the MeshSync deployment mode, and flush MeshSync data.
- **Configure Controllers** (Kubernetes only) tunes the Operator, MeshSync, and Broker for that cluster. See [Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}}).
- **Copy link** copies a direct link to the Connection.

### Save over an existing Connection

On the local provider, sending `POST /api/integrations/connections` with the ID of a stored Connection updates that Connection:

- **Every kind except Kubernetes:** a supplied credential ID, name, type, or subtype replaces the stored one, and an omitted one is kept. Metadata is always replaced, even when the request has none, so send all of it.
- **Kubernetes:** a supplied credential ID replaces the linked one. Other stored details, including the MeshSync deployment mode, are kept, and only empty ones are filled in.
- **Status** is not changed by a save, unless the stored Connection has none.
- **Kind** cannot be changed. A request with a different kind fails and leaves the stored Connection as it was.

## Group Connections into Environments

Use the **Environments** column to assign a Connection to one or more [Environments]({{< ref "concepts/logical/environments.md" >}}). With permission to assign Connections to Environments, select an existing Environment. If you also have permission to create Environments, you can type a new name to create and assign one. The creation hint stays visible even when the field has focus or the Connection already has assigned Environments. Environments are how you target a deployment at a set of clusters and how you share Connections with your team through [Workspaces]({{< ref "concepts/logical/workspaces.md" >}}).

## Remove a Connection

{{< tabpane text=true >}}
{{% tab header="Meshery UI" %}}
Open the Connection's **Status** menu, choose **Delete**, and review the details before confirming. If a Kubernetes Connection is **Registered**, choose **Ignore** first. Once the status changes to **Ignored**, reopen the menu and choose **Delete**. For other states, check the [available actions](#change-a-connections-state).

On the local provider, this marks the Kubernetes Connection as **Deleted** and starts cleanup. To remove the Connection and its Kubernetes context records, use the **mesheryctl** tab.
{{% /tab %}}
{{% tab header="mesheryctl" %}}
To remove the Connection record and its linked Kubernetes contexts on the local provider, run the following command with the Connection ID. You can run it directly without changing the status first.

```bash
mesheryctl connection delete <connection-id>
```
{{% /tab %}}
{{< /tabpane >}}

Meshery keeps the collected MeshSync data if another Kubernetes context references the same cluster. Otherwise, it clears the data in the background. The cluster and its shared Operator, MeshSync, and Broker stay in place. To remove them once nothing uses them, see [One Operator per cluster]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#one-operator-per-cluster-shared-by-every-connection" >}}).

## Lifecycle FAQs

<details>
<summary>
<strong>Question:</strong> Meshery is a collaboration platform. When I bring my infrastructure under Meshery's management, will my Kubernetes clusters be available to all other users? Can other people access my cluster?
</summary><strong>Answer:</strong> <p>Only if you explicitly allow it. These controls apply:</p>
<p><b>1. Ownership:</b> The person who provides the Kubernetes context creates and owns the Connection to that cluster. That person may share the Connection with others on their teams.</p>
<p><b>2. Permission:</b> To grant team members access, create an Environment, assign the Kubernetes Connection to it, then create a Workspace and assign the Environment to it. Members of the teams you share the Workspace with can then access the cluster.</p>
<p><b>3. Connectivity:</b> Those people also need a network path to the cluster. There are two common setups:</p>
<p>3.a) The other user runs their own Meshery Server (or signs into a shared instance such as the Playground) and sees the Connection when they sign in. Their Meshery Server must be able to reach your Kubernetes API server over the network.</p>
<p>3.b) The other user signs into your Meshery Server, which already has network access to your cluster. You then need to make your Meshery Server reachable to them, for example over a VPN.</p>
<p>For more information, see <a href="{{< ref "reference/extensibility/authorization/index.md" >}}">Remote Provider Permissions</a>.</p>
</details>

{{< discuss >}}
