---
title: Hello Kubernetes with Dapr
description: Recreate the Dapr Hello Kubernetes quickstart in Meshery Playground. Bring a Meshery Design from the Catalog into your account, deploy two Dapr-enabled apps and a Redis state store, and watch orders flow - all from the browser.
model: dapr
params:
   kind: Component
categories: [tutorials]
weight: 30
aliases:
- /guides/tutorials/hello-kubernetes-with-dapr
---

This tutorial recreates the [Dapr Hello Kubernetes quickstart](https://github.com/dapr/quickstarts/tree/master/tutorials/hello-kubernetes) in the [Meshery Playground]({{< ref "installation/playground.md" >}}). You work entirely in the browser: you bring a ready-made design from the [Meshery Catalog]({{< ref "concepts/architecture/catalog/index.md" >}}) into your Playground account, inspect and adjust it in [Kanvas]({{< ref "extensions/extensions/kanvas/index.md" >}}) (formerly MeshMap), deploy it to the Playground cluster, and watch two Dapr-enabled applications exchange orders.

You do not need `kubectl` for the main path. Where a command-line step is still useful - installing Dapr or Redis, or calling the app directly - it is folded into a collapsible section as an alternative.

## What you will build

The quickstart is a small distributed application made of two apps and a state store. [Dapr](https://docs.dapr.io/concepts/building-blocks-concept/) (the Distributed Application Runtime) gives each app a sidecar that exposes building-block APIs - here, service invocation and state management - so the app code does not need to know which infrastructure backs them.

| Piece | Kind | What it does |
|---|---|---|
| `nodeapp` | Kubernetes Deployment and Service | A Node.js API. It receives `POST /neworder`, logs the order, and saves it through the Dapr state API. `GET /order` reads the last order back, and `GET /ports` reports the Dapr sidecar endpoints it uses. |
| `pythonapp` | Kubernetes Deployment | A Python loop. About once a second it creates an order and calls `nodeapp` through Dapr service invocation. |
| `statestore` | Dapr Component (`state.redis`) | Tells the Dapr sidecar how to reach Redis for state. |
| Redis | Kubernetes workload (installed separately) | Stores the order state. The design expects a Service named `redis-master` and a Secret named `redis` with a `redis-password` key. |
| Dapr sidecars | Injected `daprd` containers | Mediate service invocation and state access for each app Pod. |

How the pieces talk:

1. The Dapr control plane injects a sidecar into each app Pod because the Pod template carries `dapr.io/enabled: "true"` and a `dapr.io/app-id`.
2. `pythonapp` posts an order to its local sidecar and identifies the target with the `dapr-app-id: nodeapp` header. The sidecar discovers `nodeapp` and forwards the request.
3. `nodeapp` writes the order to its local sidecar's state API (`POST /v1.0/state/statestore`). The sidecar uses the `statestore` component to write to Redis.

## Before you begin

- A Meshery Playground account. [Sign in or create one]({{< ref "installation/playground.md" >}}) - the Playground is free and connects you to live clusters.
- Basic Kubernetes vocabulary: Deployment, Service, Pod, namespace, custom resource.
- Optional: `kubectl` and `helm` if you want to run the command-line alternatives, and `mesheryctl` for the design import alternative.

## Reference designs

Two Catalog entries go with this tutorial:

- **[Hello Kubernetes Tutorial](https://meshery.io/catalog/troubleshooting/hello-kubernetes-tutorial-107f4fc2-0655-4d00-be3d-164947159647.html)** is both the starting point and the finished example. It contains the `nodeapp` Deployment and Service, the `pythonapp` Deployment, the `statestore` Dapr Component, and a `default` Namespace. Start from it if you want a guided tour of a working design, or clone it when you get stuck.
- **[Dapr with Kubernetes events](https://meshery.io/catalog/observability/dapr-with-kubernetes-events-e31a3c6d-2102-4215-8ea2-3ab399ca29f6.html)** is another published design that combines a Dapr Component with a Kubernetes workload - a good next stop after this lab. Browse both designs alongside the [Dapr model]({{< ref "extensions/models/dapr/index.md" >}}).

## Step 1: Sign in to the Playground

1. Open https://playground.meshery.io.
2. Sign in with GitHub, Google, or an email address.
3. You land on the Meshery dashboard. The Playground connects you to live clusters; there is nothing to install on your machine.

## Step 2: Make sure Dapr and Redis are available

The design's apps expect two things in the cluster you deploy to:

- **The Dapr control plane**, which injects the `daprd` sidecar into annotated Pods.
- **A Redis state store** at `redis-master:6379`, with a Secret named `redis` that holds the password in the `redis-password` key. This is the address the design's `statestore` component uses.

Check first. Open Kanvas in Operator mode (https://playground.meshery.io/extension/meshmap, then the second of the two mode icons at the top center of the canvas) and browse the cluster:

- Is there a `dapr-system` namespace with `dapr-operator`, `dapr-sentry`, and `dapr-sidecar-injector` Pods?
- Is there a `redis-master` Service, and a `redis` Secret in the namespace you will deploy to (the design uses `default`)?

If both are there, skip to Step 3. The Playground cluster may already provide one or both; if something is missing, install it once.

### Install Dapr

Meshery knows the [Dapr model]({{< ref "extensions/models/dapr/index.md" >}}) from Artifact Hub, but the control plane itself runs in the cluster. Installing the control plane is cluster-wide. On a shared Playground, do this only if no other user depends on a different Dapr version and you are allowed to add cluster-scoped resources there; otherwise use a cluster where Dapr is already available:

1. Download the Dapr Helm chart (the command is in the CLI section below). The chart is also what a cluster administrator would install.
2. In Meshery, go to **Configuration** > **Designs** and click **Import Design**. Name it `dapr-control-plane`, choose **File Upload**, and upload the chart archive. Meshery renders the chart with the `default` release namespace, so the imported control plane components use the `default` namespace; change their namespace to `dapr-system` before deploying if you want to match the CLI install.
3. Deploy the imported design to the Playground cluster, following the same steps as [Step 5](#step-5-deploy-the-design).
4. Return to Operator mode and confirm the `dapr-operator`, `dapr-sentry`, and `dapr-sidecar-injector` Pods are running in the namespace you deployed them to (`default` unless you changed it above).

<details>
<summary>CLI: install the Dapr control plane</summary>

```bash
helm repo add dapr https://dapr.github.io/helm-charts/
helm repo update
helm pull dapr/dapr --version 1.19   # downloads the 1.19 chart for the UI import above
helm upgrade --install dapr dapr/dapr \
  --version=1.19 \
  --namespace dapr-system \
  --create-namespace \
  --wait
kubectl get pods --namespace dapr-system
```

The CLI commands above pin Dapr 1.19, the release these steps were verified against on 2026-12-20. If that chart is no longer available or you need a newer release, change `--version` and re-check the CRD and component compatibility notes.

If you have the Dapr CLI and want Redis and Zipkin installed as well, `dapr init -k --dev` installs the control plane plus `dapr-dev-redis` and `dapr-dev-zipkin` in the `default` namespace. Then point the design's `statestore` at `dapr-dev-redis-master:6379` with the Secret `dapr-dev-redis`, as described in Step 4.

{{% alert color="warning" title="Helm chart CRDs" %}}
The Dapr Helm chart keeps its custom resource definitions in a `crds/` directory, which Helm installs before the chart templates. If a design imported from the chart deploys the control plane but the `Component` kind is still unknown, install the CRDs from the chart's `crds/` directory with `kubectl apply -f crds/` (or install the chart with Helm instead).
{{% /alert %}}

</details>

### Install Redis

If the Playground has no `redis-master` Service, deploy the Bitnami Redis chart into the `default` namespace:

1. Pull the chart into a file you can import.
2. In Meshery, go to **Configuration** > **Designs** > **Import Design**, name it `redis-state-store`, and upload the chart archive.
3. In the design, set the Redis workload's image repository to `bitnamilegacy/redis`. Chart 17.11.3 points at a `bitnami/redis` tag that Bitnami has moved to that repository.
4. Deploy it to the Playground cluster, following [Step 5](#step-5-deploy-the-design).
5. Confirm in Operator mode that the `redis-master` Service and the `redis` Secret exist.

<details>
<summary>CLI: install Redis</summary>

```bash
helm pull oci://registry-1.docker.io/bitnamicharts/redis --version 17.11.3
helm install redis oci://registry-1.docker.io/bitnamicharts/redis \
  --version 17.11.3 \
  --namespace default \
  --set "architecture=standalone" \
  --set "master.persistence.size=1Gi" \
  --set "image.repository=bitnamilegacy/redis"
kubectl get service redis-master
kubectl get secret redis
```

The chart creates the `redis-master` Service on port 6379 and the `redis` Secret with the `redis-password` key, which is exactly what the design's `statestore` component expects. The Bitnami Redis chart is pinned to 17.11.3, the version these steps were verified against on 2026-12-20; adjust `--version` if you need a newer release. Chart 17.11.3 defaults to the `docker.io/bitnami/redis:7.0.11-debian-11-r12` image, which Bitnami has moved to the `bitnamilegacy` repository, so the command above overrides `image.repository`; without that override the Redis Pod cannot pull its image on a fresh cluster. If your cluster already has Redis under another name, keep it and change the component in Step 4 instead.

</details>

## Step 3: Bring the design into your account

1. Open the [Hello Kubernetes Tutorial design](https://meshery.io/catalog/troubleshooting/hello-kubernetes-tutorial-107f4fc2-0655-4d00-be3d-164947159647.html) in the Catalog.
2. Download it with the **Download** link ([direct design.yml](https://meshery.io/catalog/107f4fc2-0655-4d00-be3d-164947159647/0.0.1/design.yml)).
3. In the Playground, go to **Configuration** > **Designs** and click **Import Design**.
4. Enter a unique name such as `hello-kubernetes-demo` (replace `demo` with your own handle).
5. Choose **File Upload**, select the `design.yml` file you downloaded, and click **Import**.

Importing only stores the design. Nothing is deployed yet. Alternatively, the Catalog page's **Open in Playground** button opens the design in Kanvas, where you can save a copy to your account.

<details>
<summary>CLI: import the design with mesheryctl</summary>

First point `mesheryctl` at the Playground, then import:

```bash
mesheryctl system context create playground --url https://playground.meshery.io --set
mesheryctl system login
mesheryctl design import -f design.yml -n hello-kubernetes-demo
mesheryctl design list
```

`mesheryctl system context view` should show `https://playground.meshery.io` before you import or deploy anything. Signing in to the Playground in your browser does not configure `mesheryctl` by itself.

</details>

## Step 4: Inspect and adjust the design

1. Open Kanvas Designer at https://playground.meshery.io/extension/meshmap and choose your design from the Designs panel, or open it from **Configuration** > **Designs**.
2. Confirm the design contains the expected components: a `nodeapp` Deployment and Service, a `pythonapp` Deployment, a `statestore` Dapr Component, and a `default` Namespace. Kanvas may also show the Pods and containers each Deployment resolves to as nested components.
3. Look at the two app Deployments. Their Pod templates carry the Dapr annotations:

    | Annotation | Value in this design | What it does |
    |---|---|---|
    | `dapr.io/enabled` | `"true"` | Asks the control plane to inject a sidecar. |
    | `dapr.io/app-id` | `nodeapp` or `pythonapp` | Names the app for service discovery. |
    | `dapr.io/app-port` | `"3000"` on `nodeapp` | Tells the sidecar where the app listens. |
    | `dapr.io/enable-api-logging` | `"true"` | Writes sidecar API calls to the `daprd` logs. |

4. Check the `statestore` component's configuration:
    - `redisHost`: `redis-master:6379`
    - `redisPassword`: `secretKeyRef` with name `redis` and key `redis-password`

    If your Redis uses a different address, edit those fields. For example, on a cluster set up with `dapr init -k --dev`, set `redisHost` to `dapr-dev-redis-master:6379` and the Secret name to `dapr-dev-redis`. You can edit the YAML in the Design Configurator or the component's form in Kanvas.
5. Save the design and wait for the save indicator to confirm.

<details>
<summary>Reference: the statestore component</summary>

```yaml
apiVersion: dapr.io/v1alpha1
kind: Component
metadata:
  name: statestore
spec:
  type: state.redis
  version: v1
  metadata:
  - name: redisHost
    value: redis-master:6379
  - name: redisPassword
    secretKeyRef:
      name: redis
      key: redis-password
auth:
  secretStore: kubernetes
```

This is the shape stored in the design. The upstream quickstart's `deploy/redis.yaml` uses the same fields with the `dapr-dev-redis` names.

</details>

## Step 5: Deploy the design

1. Go to **Configuration** > **Designs**, open the action menu (⋮) for your design, and click **Deploy**. The deployment wizard opens.
2. **Validate Design.** Meshery checks each component against its schema. Fix anything it reports, then continue.
3. **Identify Environments.** Select the Playground cluster (or the Environment that contains it). If no Environment is listed, your cluster Connection is not assigned to one yet; see [Registering a Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}).
4. **Dry Run.** Meshery sends the design to the cluster's API server as a server-side dry run and lists the errors it would hit. Common ones here are a missing `Component` CRD or a missing namespace. Fix the cause rather than bypassing the errors.
5. **Finalize Deployment.** Review the summary and click **Deploy**.
6. Read the deployment summary. It lists each component's result on each cluster. Meshery also posts the result to the Notification Center.

{{% alert color="info" title="Playground clusters reset daily" %}}
Deployments in the Playground clusters are wiped on a daily reset, but your design stays in your account. If the cluster is reset mid-lab, check whether the Dapr control plane and Redis from Step 2 were removed and restore them first, then deploy the design again.
{{% /alert %}}

## Step 6: Observe orders and API calls

1. In Kanvas, switch to Operator mode and open the `default` namespace.
2. Find the Pods: `nodeapp-*` and `pythonapp-*` should each have two containers (`node` or `python`, plus `daprd`), and the Redis Pod should be running too.
3. Open the logs for the `nodeapp` Pod, container `node`. Within a few seconds you should see the order loop:

    ```
    Got a new order! Order ID: 1
    Successfully persisted state for Order ID: 1
    Got a new order! Order ID: 2
    Successfully persisted state for Order ID: 2
    ```

    Two lines per order mean the Node app received the request and the sidecar stored it in Redis.

4. Open the `daprd` container logs for `pythonapp` and `nodeapp`:
    - `pythonapp`'s sidecar logs the outgoing `POST /neworder`.
    - `nodeapp`'s sidecar logs the incoming request and the state write, `POST /v1.0/state/statestore`.
5. If the `pythonapp` container (`python`) logs errors instead, it cannot reach `nodeapp` yet. It retries every second; check that `nodeapp` is running and its sidecar is healthy.

## Step 7: Call the app yourself (optional)

The quickstart uses port forwarding and `curl`. The same works from a machine with `kubectl` pointed at the cluster.

<details>
<summary>CLI: port-forward and curl</summary>

```bash
kubectl port-forward service/nodeapp 8080:80
```

In another terminal:

```bash
curl http://localhost:8080/ports
curl --request POST \
  --data '{"data":{"orderId":"42"}}' \
  --header "Content-Type: application/json" \
  http://localhost:8080/neworder
curl http://localhost:8080/order
```

- `/ports` returns the Dapr sidecar endpoints the Node app uses (by default `http://localhost:3500` for HTTP and `http://localhost:50001` for gRPC).
- `/neworder` returns an empty 200 response on success.
- `/order` returns the last persisted order, for example `{"orderId":"42"}`, or the latest order number written by `pythonapp`.

If your Playground role allows exec, you can run the same curls from a terminal in the `nodeapp` Pod in Operator mode, without port forwarding.

</details>

## Step 8: Clean up

1. In **Configuration** > **Designs**, open your design's actions and click **Undeploy**. Step through the wizard, select the same cluster, review the dry run, and confirm.
2. Check the summary for failed or withheld components before you assume the cluster is clean.
3. If you installed Redis or Dapr only for this tutorial and nobody else on the Playground uses them, remove them too. For the UI path, undeploy the `redis-state-store` and `dapr-control-plane` designs the same way you undeployed the app design. For the CLI path, run the uninstall commands below. On a shared cluster, leave shared components in place.

<details>
<summary>CLI: uninstall</summary>

```bash
helm uninstall redis --namespace default
helm uninstall dapr --namespace dapr-system
```

Only remove Dapr if you installed it for this tutorial and no other Playground user depends on it.

If you used `dapr init -k --dev` to install the control plane plus Redis and Zipkin, remove those dev resources with Dapr's own uninstall command instead of the Helm commands above:

```bash
dapr uninstall -k --dev
```

`--dev` removes the `dapr-dev-redis` and `dapr-dev-zipkin` deployments along with the Dapr control plane. Only add `--all` if you also want to remove the Dapr CRDs; removing a CRD deletes its custom resources in every namespace, so inspect and back up any Components, Configurations, or other Dapr custom resources you want to keep before using it, and make sure no other Dapr installation on the cluster needs the CRDs.

</details>

## Optional: build the design yourself in Kanvas

Instead of importing the Catalog design, you can assemble it in Kanvas Designer:

1. Create a new design and name it.
2. From the Kubernetes model, drag a Deployment and a Service onto the canvas. Configure the Deployment with the `ghcr.io/dapr/samples/hello-k8s-node:latest` image, port 3000, and the Dapr annotations from Step 4. Configure the Service to select the Deployment's `app: node` label on port 80, targeting port 3000.
3. Drag a second Deployment for `pythonapp` with image `ghcr.io/dapr/samples/hello-k8s-python:latest` and its own annotations.
4. From the Dapr model, drag a `Component`, set its name to `statestore`, type `state.redis`, and add the `redisHost` and `redisPassword` metadata from Step 4.
5. Draw the relationships Kanvas suggests between the Service and the Deployment, validate, and deploy.

The manifests are in the quickstart's [`deploy/`](https://github.com/dapr/quickstarts/tree/master/tutorials/hello-kubernetes/deploy) directory if you want to compare field by field.

## Troubleshooting

| Symptom | Fix |
|---|---|
| Pods stay in `ContainerCreating`, or there is no `daprd` container | The Dapr control plane is not running, or the sidecar injector is missing. Check the `dapr-system` Pods, and confirm the annotations are on the Pod template, not only the Deployment metadata. |
| Dry run: `no matches for kind "Component"` | The Dapr CRDs are not installed. Install the Dapr chart (Step 2), including its `crds/` directory. |
| `nodeapp` logs `Failed to persist state` or returns 500 on `/order` | The `statestore` cannot reach Redis. Check the Service and Secret names, that Redis is running, and that the component is in the same namespace as the apps. |
| `pythonapp` logs connection errors | `nodeapp` is not ready yet; the loop retries every second. Check `nodeapp` and its sidecar first. |
| No Environments in the deploy wizard | Assign your cluster Connection to an Environment. See [Registering a Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}). |
| The `redis` image cannot be pulled | For chart 17.11.3, set the image repository to `bitnamilegacy/redis`. Otherwise use another Redis deployment or the Playground's existing Redis, then update `statestore` in Step 4. |
| Orders are stored but `/order` is empty | No order has been written yet, or the key changed. Wait for the `pythonapp` loop, or post an order yourself (Step 7). |
| Design shows a component as ignored | Check its status in the design. `ignored` components are skipped on deploy; set them to `enabled` if you need them. |

## What you learned

You recreated the Dapr Hello Kubernetes quickstart with Meshery:

- A **Design** holds the Deployment, Service, and Dapr Component resources, and deploying it applies them together.
- **Dapr sidecars** are injected from Pod annotations, and they give the apps service invocation and state management without app-level networking code.
- A **Dapr Component** is just another design component: Meshery stores it, validates it, and deploys it.
- **Kanvas Operator mode** lets you inspect Pods and read logs without leaving the browser.

Next steps:

- Publish your working design to the Catalog so others can clone it. See [Catalog]({{< ref "concepts/architecture/catalog/index.md" >}}).
- Extend the app with Dapr pub/sub: add a `pubsub.redis` Component and a `Subscription`, then compare with the [Dapr with Kubernetes events](https://meshery.io/catalog/observability/dapr-with-kubernetes-events-e31a3c6d-2102-4215-8ea2-3ab399ca29f6.html) design.
- Explore the [Dapr model]({{< ref "extensions/models/dapr/index.md" >}}) and the other Dapr designs in the Catalog.
- Read the Dapr docs on [service invocation](https://docs.dapr.io/developing-applications/building-blocks/service-invocation/) and [state management](https://docs.dapr.io/developing-applications/building-blocks/state-management/).

## Related docs

- [Using Meshery Playground]({{< ref "installation/playground.md" >}})
- [Creating a Meshery Design]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}})
- [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}})
- [Deploying a Design]({{< ref "guides/infrastructure-management/deploying-a-design.md" >}})
- [Designs]({{< ref "concepts/logical/designs.md" >}})
- [Catalog]({{< ref "concepts/architecture/catalog/index.md" >}})
- [Kanvas]({{< ref "extensions/extensions/kanvas/index.md" >}})
- [Dapr model]({{< ref "extensions/models/dapr/index.md" >}})
- [mesheryctl design import]({{< ref "reference/mesheryctl/design/import.md" >}})
- Dapr: [Deploy Dapr on Kubernetes](https://docs.dapr.io/operations/hosting/kubernetes/kubernetes-deploy/), [Hello Kubernetes quickstart](https://github.com/dapr/quickstarts/tree/master/tutorials/hello-kubernetes)
