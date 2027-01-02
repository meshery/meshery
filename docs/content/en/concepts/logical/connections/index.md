---
title: Connections
description: Meshery Connections are managed and unmanaged resources that either through discovery or manual entry are managed by a state machine and used within one or more Environments.
aliases:
- /concepts/connections/
---
Meshery Connections are managed and unmanaged resources that either through discovery or manual entry are tracked by Meshery. Connections can be assigned as resources to an Environment. 

{{% alert color="info" title="Connections as resources in Environments" %}}
Meshery Environments allow you to logically group related [Connections]({{< ref "concepts/logical/connections/index.md" >}}) and their associated [Credentials]({{< ref "concepts/logical/credentials.md" >}}). Environments make it easier for you to manage, share, and work with a collection of resources as a group, instead of dealing with all your Connections and Credentials on an individual basis.
{{% /alert %}}

{{% alert color="dark" title="Managed vs Unmanaged Connections" %}}
Managed Connections are those that are discovered by MeshSync and are managed by Meshery. Unmanaged Connections are those that are manually added by the user and are not managed by Meshery.
{{% /alert %}}

Bringing a cluster that already runs production workloads under Meshery's management? See [Bringing Existing Infrastructure Under Meshery Management]({{< ref "guides/infrastructure-management/managing-existing-infrastructure.md" >}}) for what discovery does - and deliberately does not do - to pre-existing resources.

## States and the Lifecycle of Connections

Meshery tracks the status of each connections throughout the connection's lifecycle. Meshery is intentional about the currently assigned state and which state a connection may or may not transition to and from. To better understand connection states and their meaning, let's consider an example in which you a `Kubernetes` cluster with `Prometheus` installed.

![States for Kubernetes Cluster Connections](./images/states-for-kubernetes-cluster-connections.svg)

### State: Discovered

When [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) discovers a resource (or one is provided as part of config) that Meshery can integrate with, a connection is created in the `Discovered` state. At this point the connection has not been tested for reachability or usability; that is, Meshery has not yet attempted to connect to or manage it.

When a connection has been discovered, it will be listed in the MeshSync browser / Connections table in Meshery UI. You can self transition a particular connection to [Register](#state-registered) / [Ignore](#state-ignored) state.

> Example: MeshSync discovers Prometheus components and inform Meshery Server about available Prometheus connection, but Meshery is yet to [connect](#state-connected) and start scraping metrics.

### State: Registered

The connection in this state is saved but is not yet being used. A Kubernetes cluster has been verified as reachable by this point; for any other kind, this state does not mean the connection was checked. Creating a connection checks it, if its kind has a check, before it moves to [Connected](#state-connected). Almost all reachable connections will auto transition to Registered state from [Discovered](#state-discovered) state and it is up to the user what to do with this connection (i.e. User needs to administratively process the connection). It can be transitioned to [Connected](#state-connected) and [Maintenance](#state-maintenance).<br>
For a Kubernetes cluster, auto transition to [Not Found](#state-not-found) will occur if registration fails or Meshery can no longer reach the cluster.

> Example: User manually selects the registered Prometheus connection and transition to the [connected](#state-connected) state (i.e. User administratively processes the connection).

### State: Connected

The connection in this state is administratively processed and being actively managed by Meshery. User can interface and invoke set of actions with the connection.<br>
From this state the transition can happen to either [Maintenance](#state-maintenance) or [Ignore](#state-ignored) state.<br>
Auto transition to [Disconnected](#state-disconnected) state will occur if Meshery can no longer communicate with the connection, which can occur due to connectivity issue/AuthN-AuthZ/connection was deleted outside Meshery or any other issue.

> Example: Meshery is communicating with Prometheus APIs to scrape metrics and present it in the UI.

_Certain connections can auto-transition to connected state._

### State: Ignored

The connection is administratively processed to be ignored from Meshery's view of management. Meshery will not re-discover this connection even when current user session gets expired.

> Example: Meshery server will stop/not scrape metrics from Prometheus. Though, the previous data (if connected previously) will continue to exist and user needs to manually delete.

{{% alert color="info" title="Ignored versus Disconnected" %}}
You might intentionally choose to have Meshery ignore a given Prometheus connection, explicitly leaving in Meshery's field of view, but identifying it as a connection not to manage. This is distinctly different than a Prometheus that Meshery was managing, but has been turned off/uninstalled and now Meshery is disconnected from the Prometheus.
{{% /alert %}}

### State: Maintenance

The connection is administratively processed to be offline for maintenance tasks. This is different from being [Disconnected](#state-disconnected)/[Ignored](#state-ignored).

### State: Disconnected

The connection was previously [discovered](#state-discovered)/[registered](#state-registered)/[connected](#state-connected) but is not available currently. This could happen due to connectivity issue/AuthN-AuthZ/connection was deleted outside meshery/administratively disconnected.

> Example: Prometheus crashed/API token provided at time of registration is revoked.

{{% alert color="info" title="Disconnected vs Deleted" %}}
The connection was previously connected but is unreachable due to connectivity issue/AuthN-AuthZ/connection was **deleted outside Meshery** i.e. Connection was deleted beyond the Meshery's view of management.
{{% /alert %}}

### State: Deleted

The connection is administratively processed to be deleted and removed from Meshery's view of management. All the available/collected data will also be deleted.

> Example: Prometheus metrics will no longer be accessible to you from the Meshery UI.

### State: Not Found

The connection could not be verified (for example, registration failed or the resource is no longer available). This is an automatic transition; users do not administratively set Not Found. The user can delete the connection or try re-registering.

{{% alert color="info" title="Not Found vs Disconnected" %}}
You might attempt to transition to Connected state but the connection is unavailable now due to being deleted/some other reason. This is distinctly different than a cluster with Prometheuses installed for `application monitoring` which was connected previously but is now unreachable from Meshery's view of management due to change in API token/similar issue.
{{% /alert %}}

_Connections like **Registration of Meshery server with remote provider** (and few other connection types) can self transition to the valid states._

## Renaming Connections

A connection's name is what Meshery UI shows for it. It starts out as the name Meshery discovered (for a Kubernetes cluster, the name of its kubeconfig context) or the name you gave it in the Connection Wizard. To change it, open **Lifecycle → Connections**, hover over the connection and click the pencil button that appears next to its name, type the new name and press **Enter** (or click the check mark). Press **Escape**, or click the close button, to keep the old name. Renaming keeps the connection's ID, so its environments, credential and state stay as they were. A name cannot be blank, and leading and trailing spaces are removed. For a Kubernetes connection this is the same name you can change in its **Configure** dialog, and renaming does not change the cluster it points to. Renaming needs permission to edit connections, and a deleted connection cannot be renamed.

## Registering Connections with Remote Providers

{{% alert color="info" title="Use the Connection Wizard" %}}
The [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}) is the canonical, guided way to register or update any Connection from the Meshery UI. The summary below describes the same flow conceptually.
{{% /alert %}}

To register a connection with a remote provider, you need to follow these steps:

1. Obtain any required credentials or access tokens from the target system or provider.
2. Open the Meshery UI, navigate to **Lifecycle → Connections**, and click **Create Connection** to open the [Connection Wizard]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}).
3. In **Choose Connection**, select the connection kind you want to create.
4. In **Configure Connection** (or **Import Kubeconfig** for Kubernetes), fill in the connection details, and in **Associate Credential** (when applicable), select an existing credential or create a new one.
5. In **Review & Create** (or **Review Contexts** for Kubernetes), review your details and click **Create Connection** (or **Import** for Kubernetes).

When you click **Create Connection**, Meshery registers the connection and then immediately attempts to connect to it (verifying reachability and credentials unless **Bypass credential verification** is enabled). On success, or when verification is bypassed, the connection transitions to the **Connected** state; if connecting fails after registration, it remains **Registered**, and if an error occurs during creation, the wizard displays the error on **Review & Create** so you can retry. For Kubernetes (**Import**), reachable clusters connect when selected, while unreachable or failed contexts remain unconnected or report import errors on **Review Contexts**.

Note that some connections, such as the registration of Meshery server with remote providers, can self-transition to valid states.

For more information on the different states and the lifecycle of connections, refer to the documentation above.

![Meshery Server Registration with Remote Providers](./images/meshery-server-registration-with-remote-providers.svg)



Meshery supports different kinds of connections, and each handles transitions between their statuses differently. 
