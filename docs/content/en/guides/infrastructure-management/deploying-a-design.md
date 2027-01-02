---
title: Deploying a Design
categories: [infrastructure]
weight: -3
description: Validate, dry-run, deploy, and undeploy a Meshery Design on the Kubernetes clusters in your Environments, and read the deployment results.
---

Use this guide to put a [Design]({{< ref "concepts/logical/designs.md" >}}) onto one or more of your Kubernetes clusters, check what happened, and remove it again. Meshery deploys a design to the clusters you pick from your [Environments]({{< ref "concepts/logical/environments.md" >}}), so you can deploy the same design to a staging cluster and a production cluster in one pass.

## Before you begin

- A design in Meshery. Create one with the [Design Configurator]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}}) or [import]({{< ref "guides/configuration-management/import-export-designs.md" >}}) your Kubernetes manifests, Helm chart, Docker Compose file, or Kustomize package.
- At least one Kubernetes [Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}) in the **Connected** state.
- That Connection assigned to an Environment. The deployment wizard only offers clusters that belong to an Environment. To assign one, see [Sharing a Cluster with Your Team]({{< ref "guides/infrastructure-management/sharing-a-cluster-with-your-team.md#create-an-environment-and-add-the-cluster" >}}), or use the **Environments** column in **Lifecycle → Connections**.
- Permission to deploy designs. If the **Deploy** action is disabled, ask your organization admin.

## Deploy a design

1. Open **Configuration → Designs**.
2. Find your design, open its actions, and click **Deploy**. The deployment wizard opens.
3. **Validate Design.** Meshery checks every component against its schema and lists any errors by component. Fix errors in the design and start again, or click **Next** to continue.
4. **Identify Environments.** Each of your Environments appears with its Kubernetes Connections. Select a whole Environment, or select individual clusters inside it. The counter next to each Environment shows how many of its clusters you selected. Select at least one cluster, then click **Next**.

    If you see "No environments found", create an Environment and assign your cluster to it first. If an Environment shows "No connections configured", click **Add a connection**.

5. **Dry Run.** Meshery sends the design to each selected cluster's API server as a server-side dry run, without changing anything, and lists the errors it would hit, by component and cluster. Common errors are a missing CRD or a field the cluster's Kubernetes version rejects. A missing namespace is not an error when deployment would create it. If the cluster would refuse to create the namespace for your credentials, or the name is not valid, the dry run reports the missing namespace.
    - **Next** stays disabled while the dry run reports errors. Fix the design, or select **Bypass errors and initiate deployment** to deploy anyway.
    - The bypass acknowledgement applies only to the exact selected cluster set. Changing the set clears it; reordering the same clusters keeps it.
    - For components from Artifact Hub-sourced models, Meshery tries to install the CRDs and operators they need before it applies them, on every deployment from Meshery UI. The **Include Dependencies** checkbox on this step does not currently change that. See [Auto-Deployment of CRDs and Operators]({{< ref "guides/infrastructure-management/overview.md#auto-deployment-of-crds-and-operators" >}}).
6. **Finalize Deployment.** Review the design and the Environments you selected, then click **Deploy**.
7. Read the deployment summary on the last step. It lists each component's result on each cluster, with error details for any component that failed. When some or all components failed, it also shows how many failed, for example "2 of 5 components failed".

    If the last step shows one of these messages instead of a summary:
    - **Your session has expired.** Click **Log In**, then deploy again.
    - **Error** followed by a status code, or a network error. Click **Retry** to send the request again.
    - **Deployment status unknown.** Meshery accepted the request but did not report a result within 90 seconds. The deployment may still finish. Click **Open Notification Center** or check the cluster for the result.

Meshery also posts the result to the [Notification Center]({{< ref "guides/infrastructure-management/notification-management/index.md" >}}), so you can come back to it later.

## Understand partial results

Meshery deploys components in the order their `dependsOn` entries describe, deploys a custom resource after the CustomResourceDefinition of its kind in the same design, and deploys independent components in parallel. When a component fails, Meshery withholds every component that depends on it and reports each one as withheld, along with the failure that caused it. Components that don't depend on the failed one deploy normally.

When you select several clusters, Meshery supports two dependency-evaluation modes:

- **All-or-nothing (default).** If a component fails on any selected cluster, Meshery treats it as failed and withholds its dependents across all selected clusters (consistent withholding) rather than keeping cluster state consistent, because a dependency that succeeds on cluster A stays deployed there even if it fails on cluster B. Components outside that dependency chain still deploy on every cluster.
- **Per-context (`perContextDependencies=true`, opt-in, Kubernetes-only).** Note that Meshery UI does not currently send `perContextDependencies`, so per-context mode is enabled by passing `perContextDependencies=true` as a query parameter on `/api/pattern/deploy`. Each selected cluster evaluates dependencies independently while sharing one concurrency limit across all clusters. If a dependency fails (or times out waiting for readiness) on cluster B, its dependents are withheld only on cluster B and name both the blocking dependency and the context, while healthy cluster A continues deploying. On undeploy, if a dependent cannot be removed on cluster B, its dependency stays in place on cluster B while both are removed in dependency order on cluster A. Adapter-backed designs are rejected in this mode before any component is dispatched.

To fix a partial deployment, correct the failed component and deploy the design again. Meshery applies the design declaratively, so components that already exist are updated in place.

For the full rules, see the [Deployment Engine]({{< ref "concepts/architecture/deployment-engine/index.md" >}}).

## Check a design without deploying it

From the design's actions, click **Validate Design** to run only the schema check, or **Dry Run** to try the design against your clusters without deploying it. **Dry Run** opens a wizard with the first three steps of the deploy flow: **Validate Design**, **Identify Environments** (select at least one cluster), and **Dry Run**. To try other clusters, click **Back**, change the selection, and click **Next**: the new dry run starts when you return to the **Dry Run** step, replacing any that is still pending. Click **Finish** to close it. Neither action changes your clusters.

## Undeploy a design

1. Open **Configuration → Designs**.
2. Open the design's actions and click **Undeploy**.
3. Step through the same wizard. Select the clusters to remove the design from, review the dry run, and confirm. If dry-run errors require acknowledgement, changing the selected cluster set clears it, while reordering the same set preserves it.

Undeploying deletes the resources that the design describes from the selected clusters, removing dependents before what they depend on. If a component can't be removed, Meshery leaves what it depends on in place, so part of the design can keep running. Check the summary on the last step for failed and withheld components before you assume the cluster is clean. The design itself stays in Meshery, so you can deploy it again later.

{{% alert color="warning" title="Deploying from mesheryctl" %}}
`mesheryctl design deploy`, `mesheryctl design apply`, and `mesheryctl design undeploy` do not currently tell Meshery Server which clusters to target, and Meshery Server rejects a deployment that names no cluster. Deploy and undeploy designs from Meshery UI.
{{% /alert %}}

## Related

- [Creating a Meshery Design]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}})
- [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}})
- [Deployment Engine]({{< ref "concepts/architecture/deployment-engine/index.md" >}})
- [Sharing a Cluster with Your Team]({{< ref "guides/infrastructure-management/sharing-a-cluster-with-your-team.md" >}})

{{< discuss >}}
