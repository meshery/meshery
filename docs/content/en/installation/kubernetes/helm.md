---
title: Helm
categories: [kubernetes]
aliases:
- /installation/platforms/helm
display_title: false
description: Install Meshery on Kubernetes using Helm. Deploy Meshery in Kubernetes in-cluster.
---
# Install Meshery on Kubernetes Using Helm

<div class="prereqs"><h4>Prerequisites</h4>
<ol>
<li>Install <a href="https://helm.sh/docs/intro/install/" class="meshery-light">Helm</a> and <a href="https://kubernetes.io/docs/tasks/tools/" class="meshery-light">kubectl</a> on your local machine.</li>
<li>Access to the cluster where you want to deploy Meshery.</li>
<li>A kubeconfig whose current context points at that cluster.</li>
</ol>
</div>

## Install Meshery on Your Kubernetes Cluster Using Helm

{{< code code=`helm repo add meshery https://meshery.io/charts/
helm install meshery meshery/meshery --namespace meshery --create-namespace` >}}

Optionally, customize the callback URL that your Remote Provider redirects to after sign-in:

{{< code code="helm install meshery meshery/meshery --namespace meshery --set env.MESHERY_SERVER_CALLBACK_URL=https://custom-host/api/user/token --create-namespace" >}}

### Customizing Meshery's Installation with values.yaml

Meshery's Helm chart supports many configuration options. See the [Meshery Helm chart](https://github.com/meshery/meshery/tree/master/install/kubernetes/helm/meshery#readme) and [Meshery Operator Helm Chart](https://github.com/meshery/meshery/tree/master/install/kubernetes/helm/meshery-operator#readme) for more information.

#### Installing Meshery without Meshery Operator

The Meshery chart disables the `meshery-operator` subchart by default. To make that choice explicit and prevent Meshery Server from automatically deploying the Operator into connected clusters, use:

{{< code code=`helm install meshery meshery/meshery --namespace meshery --create-namespace \
  --set meshery-operator.enabled=false \
  --set-string 'env.DISABLE_OPERATOR=true'` >}}

With the subchart disabled, Helm installs Meshery without the Operator deployment or its Broker and MeshSync custom resource definitions (CRDs). Any CRDs already installed in the cluster remain in place.

If you use the upgrade command below with `values-upgrade.yaml`, add `--reuse-values` to preserve your existing release overrides, or include all of your existing overrides (including both settings above) in `values-upgrade.yaml`. Passing a new values file without `--reuse-values` or your full set of overrides discards prior settings such as `env.DISABLE_OPERATOR`, `ingress`, or custom resource configurations, which can reset them to chart defaults and allow Meshery Server to deploy the Operator again.

#### Configuring Kubernetes Configuration Location

By default, Meshery Server looks for Kubernetes configuration in the `/home/appuser/.kube` directory inside the container. To change this location, set the `KUBECONFIG_FOLDER` environment variable:

{{< code code="helm install meshery meshery/meshery --namespace meshery --set env.KUBECONFIG_FOLDER=/custom/path/to/.kube --create-namespace" >}}

A custom location helps when you give a Meshery deployment a predefined Kubernetes context or mount kubeconfig files from a custom volume.

#### Keeping the Database in a Persistent Volume

By default, the Meshery Server database lives only inside the pod and is lost when the pod is replaced. To keep it in a PersistentVolumeClaim (PVC), enable `persistence`:

{{< code code="helm install meshery meshery/meshery --namespace meshery --create-namespace --set persistence.enabled=true" >}}

Environments, workspaces, credentials, performance results and events saved with the Local provider then survive pod replacement. Designs, filters and connections are still dropped each time Meshery Server shuts down gracefully ([#24601](https://github.com/meshery/meshery/issues/24601)). For durable data in production, use a [Remote Provider]({{< ref "reference/extensibility/providers/index.md" >}}).

The chart creates a 5Gi PVC named `meshery-config` with your cluster's default StorageClass. Change this with `persistence.size`, `persistence.storageClass` and `persistence.accessModes`. For a release with another name, the PVC is named `<release>-config` if the release name contains `meshery`, and `<release>-meshery-config` otherwise. To find the name, run `kubectl get pvc --namespace meshery`.

The volume is mounted at the folder Meshery Server keeps its database in: `env.USER_DATA_FOLDER` when set, otherwise `/home/appuser/.meshery/config`.

To use a PVC you already have in the same namespace, name it:

{{< code code="helm install meshery meshery/meshery --namespace meshery --create-namespace --set persistence.enabled=true --set persistence.existingClaim=my-claim" >}}

Persistence supports one replica only. Upgrades cause a short downtime, because the old pod stops before the new one starts.

**Enabling persistence on an existing release**

A new install needs no extra flag. If the release was installed with Helm v4, turning persistence on later needs `--server-side=false` once:

{{< code code="helm upgrade meshery meshery/meshery --namespace meshery --reuse-values --set persistence.enabled=true --server-side=false" >}}

Without the flag, the upgrade fails with this error:

```
spec.strategy.rollingUpdate: Forbidden: may not be specified when strategy `type` is 'Recreate'
```

If your tool cannot pass that flag, run this command first and then upgrade as usual:

{{< code code=`kubectl patch deployment meshery --namespace meshery --type merge --patch '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'` >}}

Helm v3 does not have the flag and does not need it. Turning persistence on starts with an empty database; data already in the pod is not copied.

**Upgrading and restarting**

- Upgrade with Helm, not `mesheryctl`. `mesheryctl system update`, and `mesheryctl system start` after a stop, deploy Meshery without the PVC.
- When you upgrade with `-f` or `--set`, also pass `--reuse-values` or your own values file. Otherwise Helm goes back to the default and turns persistence off. The PVC is kept, so upgrading again with persistence enabled brings the data back.
- To restart Meshery Server, use `kubectl rollout restart deployment/meshery --namespace meshery`. On storage that several nodes can mount at once, such as NFS, do not delete the pod instead: its replacement can start on another node while the old Server is still using the database.

**Removing Meshery and its data**

`helm uninstall` keeps the PVC, including stored credentials. On Kubernetes, `mesheryctl system stop` deletes the namespace and the PVC with it, unless you pass `--keep-namespace`. `mesheryctl system start` cannot set `persistence`, so to use a kept PVC again, reinstall with Helm, using the same release name, namespace and values.

To delete the PVC and its data after uninstalling:

{{< code code="kubectl delete pvc meshery-config --namespace meshery" >}}

If the volume's reclaim policy is `Retain`, delete the PersistentVolume and its storage too.

## Enabling Distributed Tracing

Tracing is disabled unless `OTEL_CONFIG` is set. To enable it, add the following to your values file, using your collector's OTLP gRPC address:

```yaml
env:
  OTEL_CONFIG: |
    service_name: meshery-server
    endpoint: otel-collector.observability.svc:4317
    insecure: true
```

`insecure: true` sends traces without TLS. Remove it if your collector uses TLS. For more about this variable, see [Server Environment Variables]({{< ref "installation/advanced/environment-variables.md" >}}).

Applying this to an existing release replaces the Meshery Server pod. If persistence is not enabled, data stored in the pod is lost.

## Installing in an Air-Gapped Environment

If your cluster has no internet access, the chart and every image must be brought in from a private registry or loaded onto the nodes directly, and the operator-managed MeshSync and Broker images need special handling. See [Air-Gapped Installation]({{< ref "installation/kubernetes/air-gapped.md" >}}) for the full image list and procedure.

## Upgrading Meshery with Helm

To upgrade an existing Meshery deployment:

{{< code code=`helm repo update
helm upgrade meshery meshery/meshery --namespace meshery` >}}

Alternatively, run this command instead to use the upgrade-specific values file, which tunes the health checks for a rolling upgrade:

{{< code code=`helm upgrade meshery meshery/meshery --namespace meshery -f https://raw.githubusercontent.com/meshery/meshery/master/install/kubernetes/helm/meshery/values-upgrade.yaml --wait --timeout 10m` >}}

If you changed any chart values, such as `persistence.enabled`, add `--reuse-values` to that command to keep them.

The upgrade configuration includes:
- **Startup probes** to protect pods during initialization
- **Optimized probe timing** for capability reloading
- **Higher failure thresholds** to tolerate temporary unavailability during upgrades

For details, see the [Health Check Configuration Guide](https://github.com/meshery/meshery/blob/master/install/kubernetes/helm/meshery/HEALTHCHECKS.md).

## Health Checks and Monitoring

Meshery Server exposes health check endpoints modeled on the Kubernetes API server's:

- **Liveness probe** (`/healthz/live`): checks that Meshery is running and responsive.
- **Readiness probe** (`/healthz/ready`): checks that Meshery is ready to accept traffic.

### Monitoring Deployment Status

Watch the status of your Meshery pods:

{{< code code="kubectl get pods --namespace meshery -w" >}}

### Checking Health Status

To see each health check's result, query the readiness endpoint in verbose mode. The Meshery Server image does not include `curl`, so forward a local port to the deployment first:

{{< code code=`kubectl port-forward --namespace meshery deployment/meshery 8080:8080` >}}

Then, in another terminal:

{{< code code=`curl -s 'http://localhost:8080/healthz/ready?verbose=1'` >}}

**Example output:**
```
[+]capabilities ok
[i]extension extension package found
healthz check passed
```

**Legend:**
- `[+]`: the check passed.
- `[-]`: the check failed, and Kubernetes marks the pod unhealthy.
- `[i]`: informational only; it does not affect health.

### Health Check Configuration

The Helm chart configures health checks with these defaults:

- **Liveness probe**: an initial delay of 80 seconds, to allow for server startup and provider initialization.
- **Readiness probe**: an initial delay of 10 seconds, with frequent checks to detect readiness quickly.
- **Startup probe**: optional and disabled by default, for slow-starting containers.

To customize the probes, set them in your `values.yaml`:

{{< code code=`probe:
  livenessProbe:
    enabled: true
    initialDelaySeconds: 80
    periodSeconds: 12
    failureThreshold: 4
    timeoutSeconds: 5

  readinessProbe:
    enabled: true
    initialDelaySeconds: 10
    periodSeconds: 4
    failureThreshold: 4
    timeoutSeconds: 3` >}}

For guidance on configuring health checks for installation, upgrades, and troubleshooting, see the [Health Check Configuration Guide](https://github.com/meshery/meshery/blob/master/install/kubernetes/helm/meshery/HEALTHCHECKS.md).

## Post-Installation Steps

Optionally, verify the health of your Meshery deployment with <a href='{{< ref "reference/mesheryctl/system/check.md" >}}'>mesheryctl system check</a>.

You're ready to use Meshery. Open Meshery UI in your browser.

{{< installation/accessing-meshery-ui >}}

{{< related-discussions tag="meshery" >}}
