---
title: Deploy CloudNativePG with a Sample App in Meshery Playground
description: Install the CloudNativePG PostgreSQL operator in Meshery Playground, deploy a PostgreSQL cluster, and connect the sample project-tracker app to it through a Meshery Design.
model: cloudnative-pg
params:
    kind: Cluster
categories: [tutorials]
weight: 20
aliases:
- /guides/tutorials/cloudnative-pg-sample-app
---

In this tutorial, you deploy [CloudNativePG](https://cloudnative-pg.io/) (CNPG), the Kubernetes operator that manages PostgreSQL clusters, and the [sample project-tracker app](https://github.com/deepak4566/HTTPS-k8s-CloudnativePg) in the [Meshery Playground]({{< ref "installation/playground.md" >}}). You do the work in Meshery UI and [Kanvas]({{< ref "extensions/extensions/kanvas/index.md" >}}) (MeshMap): you import each manifest as a Design, inspect and validate it, deploy it, and watch the result in Operator mode. The collapsed CLI sections give the equivalent `kubectl`, Helm and `mesheryctl` commands when you want them.

By the end, the Playground cluster runs the CloudNativePG operator, a PostgreSQL cluster with a read-write Service, and the sample app connected to it.

## What you will build

- The CloudNativePG operator in the `cnpg-system` namespace.
- A PostgreSQL cluster named `my-postgresql` with a `my-postgresql-rw` Service.
- The sample app, its Service, and a HorizontalPodAutoscaler.
- A working database connection between the app and PostgreSQL, which you inspect from Meshery and, optionally, from a terminal.

## Before you begin

- A [Meshery Playground](https://playground.meshery.io) account. Sign in with GitHub, Google, or an email address. The Playground runs live clusters, so every user needs a named account.
- Basic Kubernetes vocabulary: Pod, Deployment, Service, Secret, namespace, and custom resource.
- No local installation. The CLI alternatives are optional, and each says which tool it needs.

## Starting points and the finished example

- **Model:** [CloudNativePG in the Meshery Catalog](https://meshery.io/catalog/models/cloudnative-pg) is the model that provides the `Cluster`, `Backup`, `Pooler` and other components you see in the imported Design. The same model is registered in the Playground Registry.
- **Finished example:** [cloudnative-pg-sample-app.yaml](cloudnative-pg-sample-app.yaml), on this page, is the complete app-and-database Design you import in Lab 2.
- **Related Design:** the Catalog's [postgreSQL cluster](https://meshery.io/catalog/deployment/postgresql-cluster-1e2478e0-7611-4d4f-a44f-ea02cebf7b91.html) Design deploys PostgreSQL with a different operator. Open it in Kanvas to compare how Meshery represents a database cluster before you build your own.

At the time of writing, there is no CloudNativePG Design in the Meshery Catalog. This tutorial's Design is the finished example.

## Lab 1: Install the CloudNativePG operator

CloudNativePG adds the `Cluster`, `Backup`, `Pooler`, `Database` and related custom resources to Kubernetes, and runs a controller that reconciles them. Install it once; every PostgreSQL cluster in Lab 2 is managed by it.

### 1.1 Sign in to the Playground

1. Go to the [Meshery Playground](https://playground.meshery.io) and sign in.
2. Close the **Where do you want to start?** dialog if it opens, and confirm you are on the dashboard.

Optionally, confirm that the CloudNativePG model is registered: click your avatar, choose **Registry**, open the **Models** tab, and search for `CloudNativePG`.

### 1.2 Import the operator manifest as a Design

Meshery imports a Kubernetes manifest as a Design. Importing saves the Design; it does not deploy anything.

1. Open **Configuration** > **Designs**, or go to the [Designs page](https://playground.meshery.io/configuration/designs).
2. Click **Import Design**.
3. Enter the **Design Name** `cnpg-operator`.
4. Choose **URL Import** as the upload method, and enter:

    ```text
    https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-1.31/releases/cnpg-1.31.0.yaml
    ```

    This is the operator manifest from the [CloudNativePG installation guide](https://cloudnative-pg.io/docs/current/). If you want a newer release, replace `1.31.0` with a version from the [CloudNativePG releases](https://github.com/cloudnative-pg/cloudnative-pg/releases).

5. Click **Import**.

The manifest contains the `cnpg-system` Namespace, 11 CustomResourceDefinitions, the operator Deployment `cnpg-controller-manager`, its webhook Service, RBAC, and the mutating and validating webhook configurations.

### 1.3 Inspect the Design in Kanvas

1. On the Designs page, open `cnpg-operator` in Kanvas, or open [Kanvas Designer](https://playground.meshery.io/extension/meshmap) and open the Design there.
2. The canvas is busy: the manifest has 35 resources. Use the filter to select the `cnpg-system` namespace if you want to focus on the operator.
3. Run **Validate**. It checks each component against its schema and does not contact a cluster. Fix anything it reports, then validate again.

### 1.4 Deploy the operator

1. With the Design open, click **Actions**, then **Deploy**.
2. Step through the deployment wizard:
    - **Validate Design**: resolve anything it reports.
    - **Identify Environments**: select the Playground cluster under your Environment.
    - **Dry Run**: Meshery checks the Design against the cluster without changing it. The `cnpg-system` Namespace is declared in the Design, so the dry run checks resources against it.
    - **Finalize Deployment**: review, then click **Deploy**.
3. Read the deployment summary. It lists every component's result, and any failure names the component and the reason.

### 1.5 Verify the operator

1. When the deployment finishes, click **Open in Visualizer**. Kanvas switches to Operator mode.
2. Filter the view: choose a single namespace and set it to `cnpg-system`.
3. Find the `cnpg-controller-manager` Deployment and its Pod. The Pod should be Running and Ready. The `cnpg-webhook-service` Service should also be present.
4. If the Pod is not ready, open its logs from the console panel and read the reason before you continue.

<details>
<summary>CLI alternative: install the operator with kubectl, Helm, or mesheryctl</summary>

The `kubectl` commands use the same manifest you imported above:

```sh
kubectl apply --server-side -f \
  https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-1.31/releases/cnpg-1.31.0.yaml
kubectl rollout status deployment -n cnpg-system cnpg-controller-manager
```

The Helm chart linked from the issue installs the same operator ([chart README](https://github.com/cloudnative-pg/charts/tree/main/charts/cloudnative-pg)):

```sh
helm repo add cnpg https://cloudnative-pg.github.io/charts
helm repo update
helm upgrade --install cnpg \
  --namespace cnpg-system \
  --create-namespace \
  cnpg/cloudnative-pg
```

With `mesheryctl`, import the Design and deploy it to the cluster you name with `--contexts` (see [Deploying a Design]({{< ref "guides/infrastructure-management/deploying-a-design.md" >}})).

```sh
# Point mesheryctl at the Playground first, if you have not already:
# mesheryctl system context create playground --url https://playground.meshery.io --set
# mesheryctl system login
mesheryctl design import -f https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-1.31/releases/cnpg-1.31.0.yaml -n cnpg-operator
mesheryctl design list
# Find the connection ID of the Playground's cluster, then deploy to it:
mesheryctl connection list --kind kubernetes
mesheryctl design deploy cnpg-operator --contexts <connection-id>
```

</details>

## Lab 2: Deploy PostgreSQL and the sample app

The sample app is a small Flask application that stores goals in PostgreSQL with `psycopg2`. Its repository ships a CloudNativePG `Cluster`, a Secret with database credentials, a Deployment, a Service, and an HPA. This tutorial wraps them into one Design.

Download the finished Design before you start: [cloudnative-pg-sample-app.yaml](cloudnative-pg-sample-app.yaml).

### 2.1 What is in the Design

| Resource | Kind | What it does |
| --- | --- | --- |
| `cnpg-lab` | Namespace | Holds the database and the app. Meshery creates it when it deploys the Design. |
| `my-postgresql-credentials` | Secret (`kubernetes.io/basic-auth`) | The database username and password used by both the Cluster and the app. |
| `my-postgresql` | CloudNativePG `Cluster` | A three-instance PostgreSQL cluster. The operator creates the `my-postgresql-rw` read-write Service, plus `-ro` and `-r` Services. |
| `my-app` | Deployment | Runs the sample image `deepak8934/project-tracker:1` and reads its `DB_*` environment variables from the Secret. |
| `my-app-service` | Service | Exposes the app on port 80, forwarding to the container's port 8080 inside the cluster. |
| `my-app-hpa` | HorizontalPodAutoscaler | Scales `my-app` on CPU and memory. It needs Kubernetes Metrics Server to report metrics. |

The core of the PostgreSQL cluster is a custom resource:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: my-postgresql
  namespace: cnpg-lab
spec:
  instances: 3
  storage:
    size: 1Gi
  bootstrap:
    initdb:
      database: openproject
      owner: goals_user
      secret:
        name: my-postgresql-credentials
  # ... resource requests and postInitApplicationSQL are in the file below
```

<details>
<summary>Where this Design differs from the sample repository</summary>

The sample repository is a starting point, and a few edits are needed to make it run in the Playground and for the app to work:

- **Namespace.** The sample deploys to `default`. The Design uses `cnpg-lab` so it does not collide with other Playground labs.
- **Secret and owner names.** The sample Secret's `username` is `goals_user`, but its `Cluster` declares `owner: openproject`. CloudNativePG requires the Secret's username to match the owner for the application user, so the Design sets `owner: goals_user`. The Secret is also `kubernetes.io/basic-auth`, the type CloudNativePG expects.
- **Table creation.** The app queries a `goals` table, but the sample does not create it. The Design adds `postInitApplicationSQL` to the Cluster bootstrap to create the table and give it to `goals_user`.
- **Service.** The sample uses a NodePort on fixed port 30080. The Design uses a ClusterIP Service, since the Playground is shared and you reach the app from inside the cluster.
- **HPA.** The sample allows 10 replicas at 20% CPU. The Design caps it at 3 replicas at 80% CPU to keep the shared Playground responsive.
- **Probes and requests.** The Design adds a `/health` readiness probe and small resource requests, so the HPA has a CPU request to compute utilization against and the Playground stays responsive.

</details>

### 2.2 Import the Design

1. Open **Configuration** > **Designs**.
2. Click **Import Design**.
3. Enter the **Design Name** `cloudnative-pg-sample-app`.
4. Choose **File Upload** and pick [cloudnative-pg-sample-app.yaml](cloudnative-pg-sample-app.yaml).
5. Click **Import**. Nothing is deployed yet.

### 2.3 Inspect and configure it in Kanvas

1. Open the Design in Kanvas.
2. Find the CloudNativePG `Cluster` component (search the component list for `Cluster`, under the CloudNativePG model) and double-click it. Its configuration shows `instances`, `storage`, and the `bootstrap` section.
3. If you want a lighter lab, set `instances` to `1`. Keep it at `3` if you want the operator to manage several instances.
4. Look at the relationships Meshery draws, for example the reference from the Secret to the app Deployment. The `my-postgresql-rw` Service is created by the operator at runtime, so it is not a component in the Design.
5. Run **Validate**.

### 2.4 Deploy

1. Click **Actions**, then **Deploy**.
2. Select the Playground cluster, pass the dry run, and click **Deploy**.
3. The first deployment pulls the PostgreSQL and sample-app images, so it can take a few minutes. Read the summary when it finishes.

### 2.5 Verify the deployment

1. Click **Open in Visualizer**, and filter Operator mode to the `cnpg-lab` namespace.
2. You should see:
    - The `my-postgresql` Cluster.
    - Three PostgreSQL instance Pods (or one, if you set `instances: 1`).
    - The `my-app` Pod.
    - The `my-app-service` and `my-postgresql-rw` Services.
3. Open the `my-postgresql` Cluster's details. A healthy cluster reports a primary instance and ready instances.
4. Open the logs for the `my-app` Pod from the console panel. A connection error to PostgreSQL appears per request if the database is not reachable.

<details>
<summary>CLI alternative: apply the Design and check the database and app</summary>

```sh
kubectl apply -f cloudnative-pg-sample-app.yaml

# The cluster and its instances
kubectl get cluster my-postgresql -n cnpg-lab
kubectl get pods -n cnpg-lab
kubectl get svc -n cnpg-lab my-postgresql-rw

# The goals table created by the bootstrap
kubectl exec -it -n cnpg-lab my-postgresql-1 -- \
  psql -U postgres -d openproject -c '\dt'

# The app's own database connection, using its environment variables
kubectl exec -n cnpg-lab deploy/my-app -- python -c "
import os, psycopg2
c = psycopg2.connect(
    user=os.environ['DB_USERNAME'], password=os.environ['DB_PASSWORD'],
    host=os.environ['DB_HOST'], port=os.environ['DB_PORT'],
    dbname=os.environ['DB_NAME'])
print(c.status)
"

# Reach the app from your machine. Run the port-forward in one terminal:
kubectl port-forward -n cnpg-lab svc/my-app-service 8080:80
# and curl from another:
curl http://localhost:8080/health
```

With `mesheryctl`, import the Design and then deploy it from Meshery UI:

```sh
mesheryctl design import -f cloudnative-pg-sample-app.yaml -n cloudnative-pg-sample-app
mesheryctl design view cloudnative-pg-sample-app
```

</details>

## Lab 3: Operate and observe

### 3.1 Read the live state in Operator mode

In Kanvas Operator mode, click a component to see its live configuration. For the Cluster, check `status`. For a Pod, check its phase, restarts, and container status. This is the same data `kubectl get` shows, without leaving the Playground.

### 3.2 Watch the app logs

Open the `my-app` Pod and view its logs in the console panel. Each request opens a database connection, so a healthy deployment logs no `Error while connecting to PostgreSQL` lines once PostgreSQL is ready.

### 3.3 Check the HPA

Open `my-app-hpa` in Operator mode. If Kubernetes Metrics Server is installed in the Playground cluster, it shows current CPU and memory and the current replica count. Without metrics, it shows `<unknown>` and keeps `my-app` at its minimum replica count; the app still runs.

<details>
<summary>CLI alternative: observe, fail over, and scale</summary>

```sh
# What the operator and HPA report
kubectl get cluster,pods,hpa -n cnpg-lab -o wide
kubectl describe cluster my-postgresql -n cnpg-lab | tail -30

# Fail over: delete the primary and watch CNPG promote a replica
PRIMARY=$(kubectl get cluster my-postgresql -n cnpg-lab -o jsonpath='{.status.currentPrimary}')
kubectl delete pod -n cnpg-lab "$PRIMARY"
kubectl get pods -n cnpg-lab -w

# Scale the app by hand
kubectl scale deployment my-app -n cnpg-lab --replicas=2
```

With the default three instances, deleting the primary is safe in this lab: CloudNativePG promotes a standby and the Service follows the new primary. Do not do it on a production cluster without reading the [CloudNativePG failover documentation](https://cloudnative-pg.io/docs/current/failover) first.

</details>

## Clean up

1. Open **Configuration** > **Designs**.
2. Open the actions for `cloudnative-pg-sample-app`, choose **Undeploy**, select the Playground cluster, and confirm.
3. Leave `cnpg-operator` installed. The Playground is shared, other labs may use CloudNativePG, and undeploying the operator Design deletes its CRDs, which deletes every PostgreSQL cluster and its volumes in the cluster.
4. If you installed the operator only for this lab on your own cluster, undeploy `cnpg-operator` too, after every CNPG cluster is gone.

The Playground clusters are reset daily, so any Deployment you leave behind is removed overnight. Your Designs stay in your account.

<details>
<summary>CLI alternative: clean up</summary>

```sh
kubectl delete -f cloudnative-pg-sample-app.yaml

# Only on a cluster where nothing else uses CloudNativePG:
# kubectl delete -f https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-1.31/releases/cnpg-1.31.0.yaml
# helm uninstall cnpg --namespace cnpg-system
```

The Helm chart does not remove its CRDs on uninstall, and deleting a CRD deletes every resource of that type, including PostgreSQL data on PersistentVolumeClaims. Read the [chart README](https://github.com/cloudnative-pg/charts/tree/main/charts/cloudnative-pg) before you remove anything.

</details>

## Troubleshooting

| Symptom | Likely cause and fix |
| --- | --- |
| The operator Pod is not ready | Open its logs. A failed image pull or insufficient resources is the usual cause. Re-deploy the Design after the cluster recovers. |
| Creating the Cluster fails with a webhook error | The operator or its webhook Service was not ready. Confirm `cnpg-controller-manager` is Running in `cnpg-system`, then re-deploy the app Design. |
| The Cluster stays in a setup phase | Open the Cluster's Pods and events. Check that the storage class can provision a 1Gi volume and that the instances have enough memory. |
| The app Pod is in `CrashLoopBackOff` | PostgreSQL may not be ready yet, or the image cannot run on the node architecture. The sample image is published for `linux/amd64`; build it from the sample Dockerfile for another architecture. |
| The app logs `Error while connecting to PostgreSQL` | Confirm `my-postgresql-rw` exists in `cnpg-lab` and that the Secret's username matches the Cluster's `owner`. The Design uses `goals_user` for both. |
| The HPA shows `<unknown>` | The Playground cluster has no Metrics Server. The app still runs; remove the HPA or ignore it. |
| Some components are missing from the imported Design | The corresponding model is not registered in the Registry. Refresh the Registry, then import again. The deployment summary also names components that failed. |
| The dry run reports a missing namespace | The Design declares `cnpg-lab` as a Namespace component. If you edited the Design and removed it, add it back, or deploy to an existing namespace. |

## What you learned

- Meshery imports a Kubernetes manifest as a Design, and deploys it like any other Design.
- CloudNativePG is installed once as an operator, and then manages PostgreSQL clusters as custom resources.
- The operator names the read-write Service `<cluster>-rw`, which is how the sample app reaches the primary.
- Kanvas Operator mode shows the live resources a Design created, and Meshery UI can deploy and remove them again.
- A Helm chart is not required to install an operator: the upstream release manifest works the same way.

## Related docs

- [CloudNativePG model]({{< ref "extensions/models/cloudnative-pg/index.md" >}})
- [Creating a Meshery Design]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}})
- [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}})
- [Deploying a Design]({{< ref "guides/infrastructure-management/deploying-a-design.md" >}})
- [Auto-Deployment of CRDs and Operators]({{< ref "guides/infrastructure-management/overview.md#auto-deployment-of-crds-and-operators" >}})
- [mesheryctl design import]({{< ref "reference/mesheryctl/design/import.md" >}})
- [Using Meshery Playground]({{< ref "installation/playground.md" >}})
- CloudNativePG: [documentation](https://cloudnative-pg.io/docs/), [Helm charts](https://github.com/cloudnative-pg/charts), [Artifact Hub package](https://artifacthub.io/packages/helm/cloudnative-pg/cloudnative-pg)
- Sample app: [HTTPS-k8s-CloudnativePg](https://github.com/deepak4566/HTTPS-k8s-CloudnativePg)
