# meshery

![Version: 0.6.0](https://img.shields.io/badge/Version-0.6.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square)

Meshery chart for deploying Meshery

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| Meshery Authors | <maintainers@meshery.io> |  |

## Server ServiceAccount

By default the release creates the ServiceAccount `meshery-server` for Meshery Server. Set `serviceAccount.name` to change its name, or set it to `""` to name it after the release. To run Meshery Server as an account that already exists in the release namespace, set `serviceAccount.create=false` and set `serviceAccount.name` to that account; the release then binds Meshery's ClusterRole to it and does not create it. With `serviceAccount.create=false`, `serviceAccount.name` is required.

Do not switch an existing release to `serviceAccount.create=false` while keeping the account the chart created, such as the default `meshery-server`: `helm upgrade` then deletes that ServiceAccount, and Kubernetes can no longer create Meshery pods that use it. Name an account the release does not manage, or keep the current one before upgrading with `kubectl annotate serviceaccount <name> -n <namespace> helm.sh/resource-policy=keep`, which tells Helm to leave it in place.

## Adapter ServiceAccounts

The Istio, Linkerd, Consul, Kuma, NSM and Traefik Mesh adapters use `meshery-server` by default, through each adapter's `serviceAccountNameOverride`. The release provides `meshery-server` only as the Server's ServiceAccount, so when `serviceAccount.name` changes, Helm fails for each enabled adapter that still uses `meshery-server`, unless another enabled adapter creates an account with that name. Set that adapter's `serviceAccountNameOverride` to the Server's account or to another ServiceAccount that already exists in the release namespace. Alternatively, set it to `""` so the adapter uses its own `serviceAccount` settings, for example `serviceAccount.create=true` to create a dedicated account.

## Bundled Cilium ServiceAccount

When `meshery-cilium.enabled` is `true`, the adapter uses `meshery-server` by default. If Meshery Server uses a different ServiceAccount, Helm requires an explicit Cilium account selection. Set `meshery-cilium.serviceAccountNameOverride` to the Server's account to share it, or select a separate account using these settings:

1. `meshery-cilium.serviceAccountNameOverride` selects an existing account and takes precedence over both settings below, including account creation.
2. `meshery-cilium.serviceAccount.name` selects a named account. With creation disabled, the account must already exist.
3. `meshery-cilium.serviceAccount.create=true` creates the account using the configured name or, when no name is set, the adapter's full name.

## Persistence

By default the Meshery Server database lives only inside the pod. Set `persistence.enabled=true` to keep it in a PersistentVolumeClaim, so that environments, workspaces, credentials, performance results and events saved with the Local provider survive pod replacement. Designs, filters and connections are still dropped each time the Server shuts down gracefully ([#24601](https://github.com/meshery/meshery/issues/24601)).

```console
helm install meshery meshery/meshery --namespace meshery --create-namespace --set persistence.enabled=true
```

- A new install needs no extra flag. For a release that was installed with Helm v4, turning persistence on later needs `--server-side=false` once. Without it the upgrade fails with:

  ```
  spec.strategy.rollingUpdate: Forbidden: may not be specified when strategy `type` is 'Recreate'
  ```

  ```console
  helm upgrade meshery meshery/meshery --namespace meshery --reuse-values --set persistence.enabled=true --server-side=false
  ```

  If your tool cannot pass that flag, run this first and then upgrade as usual:

  ```console
  kubectl patch deployment meshery --namespace meshery --type merge --patch '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'
  ```

  Helm v3 does not have the flag and does not need it.
- For fullnames longer than 56 characters, new database claim names include a hash. Helm with cluster access keeps a legacy claim owned by the same release. Offline renderers such as Argo CD cannot look up that claim. Before syncing an existing long-name installation, set `persistence.claimName` to the claim currently mounted by the Server Deployment so the chart continues to manage and mount it. An explicit `persistence.existingClaim` takes precedence and leaves creation to the operator.
- Upgrades that pass `-f` or `--set` also need `--reuse-values`, or your own values file. Otherwise Helm goes back to the default and turns persistence off.
- Upgrade with Helm, not `mesheryctl`. `mesheryctl system update`, and `mesheryctl system start` after a stop, deploy Meshery without the claim.
- Only one replica is supported, and upgrades cause a short downtime because the old pod stops before the new one starts (`Recreate`).
- The chart adds a required pod anti-affinity term to your `affinity`, so a replacement pod does not start on the same node until the old one is gone. Storage that several nodes can mount at once, such as NFS, can still let two Servers on different nodes share the database after a pod is deleted. On such storage, restart with `kubectl rollout restart deployment/meshery --namespace meshery` instead of deleting the pod.
- The volume is mounted at the folder the Server keeps its database in: `env.USER_DATA_FOLDER` when set, otherwise `/home/appuser/.meshery/config`.
- The chart sets the pod's `fsGroup` to `1000`, the group of the image's `appuser`, unless you set `podSecurityContext.fsGroup`.
- `helm uninstall` keeps the claim, **including stored credentials**. To use it again, reinstall with the same release name, namespace and values. To delete the data, run `kubectl delete pvc meshery-config --namespace meshery` after uninstalling.

## Values

| Key                                             | Type | Default                                                                                                                                                                                               | Description |
|-------------------------------------------------|------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------|
| affinity                                        | object | `{}`                                                                                                                                                                                                  |  |
| annotations                                     | object | `{}`                                                                                                                                                                                                  |  |
| env.ADAPTER_URLS                                | string | `"meshery-istio:10000 meshery-linkerd:10001 meshery-consul:10002 meshery-kuma:10007 meshery-nsm:10004 meshery-traefik-mesh:10006 meshery-cilium:10012"` | Optionally, pre-configure Meshery Server with the set of Meshery Adapters used in the deployment. |
| env.EVENT                                       | string | `"mesheryLocal"`                                                                                                                                                                                      |  |
| env.PROVIDER                                    | string | `""`                                                                                                                                                                                             | Use this security-related setting to enforce selection of one and only one Provider at server boot. When set to a remote provider name, the Local Provider is not registered and cannot be selected. Default is empty (chooser). See the [Remote Provider documentation](https://docs.meshery.io/reference/extensibility/providers/) for a description of what a Provider is.  |
| env.MESHERY_SERVER_CALLBACK_URL                 | string | `""`                                                                                                                                                                                                  | Configure an OAuth callback URL for Meshery Server to use when signing into a Remote Provider and your Meshery Server instance is not directly reachable by that Remote Provider. See the [Remote Provider documentation](https://docs.meshery.io/extensibility/providers#configurable-oauth-callback-url) for more details. |
| env.MESHSYNC_DEFAULT_DEPLOYMENT_MODE            | string | `"embedded"` | Configure the deployment mode for Meshsync. Possible values are `embedded` (runs as a library inside Meshery Server process, one routine per connected Kubernetes cluster) and `operator` (deployed in managed k8s cluster, managed by Meshery Operator, one deployment per connected Kubernetes cluster). See the [Meshsync deployment documentation](https://docs.meshery.io/concepts/architecture/meshsync#meshsync-deployment-mode) for more details. |
| env.PROVIDER_BASE_URLS                          | string | `"https://cloud.meshery.io,https://perf.smp-spec.io,https://cloud.layer5.io,https://platform.tata-consulting.co.uk,https://collab.eti.cisco.com,https://kickstart.metabit.com,https://provider.od10.in"`                                                                                                                                                  | Comma-separated list of Remote Provider URLs to register on this Meshery server. The first reachable provider is treated as the default. See the [Remote Provider documentation](https://docs.meshery.io/extensibility/providers) for a description of what a Provider is. |
| fullnameOverride                                | string | `""`                                                                                                                                                                                                  |  |
| image.pullPolicy                                | string | `"Always"`                                                                                                                                                                                            |  |
| image.repository                                | string | `"meshery/meshery"`                                                                                                                                                                                    |  |
| image.tag                                       | string | `"stable-latest"`                                                                                                                                                                                     |  |
| imagePullSecrets                                | list | `[]`                                                                                                                                                                                                  |  |
| ingress.annotations                             | object | `{}`                                                                                                                                                                                                  |  |
| ingress.enabled                                 | bool | `false`                                                                                                                                                                                               |  |
| ingress.hosts[0].host                           | string | `"chart-example.local"`                                                                                                                                                                               |  |
| ingress.hosts[0].paths                          | list | `[]`                                                                                                                                                                                                  |  |
| ingress.tls                                     | list | `[]`                                                                                                                                                                                                  |  |
| meshery-cilium.enabled                          | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-cilium.fullnameOverride                 | string | `"meshery-cilium"`                                                                                                                                                                                    |  |
| meshery-consul.enabled                          | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-consul.fullnameOverride                 | string | `"meshery-consul"`                                                                                                                                                                                    |  |
| meshery-consul.serviceAccountNameOverride       | string | `"meshery-server"`                                                                                                                                                                                    |  |
| meshery-istio.enabled                           | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-istio.fullnameOverride                  | string | `"meshery-istio"`                                                                                                                                                                                     |  |
| meshery-istio.serviceAccountNameOverride        | string | `"meshery-server"`                                                                                                                                                                                    |  |
| meshery-kuma.enabled                            | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-kuma.fullnameOverride                   | string | `"meshery-kuma"`                                                                                                                                                                                      |  |
| meshery-kuma.serviceAccountNameOverride         | string | `"meshery-server"`                                                                                                                                                                                    |  |
| meshery-linkerd.enabled                         | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-linkerd.fullnameOverride                | string | `"meshery-linkerd"`                                                                                                                                                                                   |  |
| meshery-linkerd.serviceAccountNameOverride      | string | `"meshery-server"`                                                                                                                                                                                    |  |
| meshery-nsm.enabled                             | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-nsm.fullnameOverride                    | string | `"meshery-nsm"`                                                                                                                                                                                       |  |
| meshery-nsm.serviceAccountNameOverride          | string | `"meshery-server"`                                                                                                                                                                                    |  |
| meshery-operator.enabled                        | bool | `true`                                                                                                                                                                                                | Enable to deploy this Meshery Operator upon initial deploymeent. Meshery Operator can be deployed post-installation using Meshery UI. |
| meshery-operator.fullnameOverride               | string | `"meshery-operator"`                                                                                                                                                                                  |  |
| meshery-traefik-mesh.enabled                    | bool | `false`                                                                                                                                                                                               | Enable to deploy this Meshery Adapter upon initial deployment. Meshery Adapters can be deployed post-installation using either Meshery CLI or UI. |
| meshery-traefik-mesh.fullnameOverride           | string | `"meshery-traefik-mesh"`                                                                                                                                                                              |  |
| meshery-traefik-mesh.serviceAccountNameOverride | string | `"meshery-server"`                                                                                                                                                                                    |  |
| mesherygateway.enabled                          | bool | `false`                                                                                                                                                                                               |  |
| mesherygateway.selector.istio                   | string | `"ingressgateway"`                                                                                                                                                                                    |  |
| metadata.name                                   | string | `"meshery"`                                                                                                                                                                                           |  |
| metadata.namespace                              | string | `"meshery"`                                                                                                                                                                                           |  |
| nameOverride                                    | string | `""`                                                                                                                                                                                                  |  |
| nodeSelector                                    | object | `{}`                                                                                                                                                                                                  |  |
| persistence.accessModes                         | list | `["ReadWriteOnce"]`                                                                                                                                                                                   | Access modes of the created claim. |
| persistence.enabled                             | bool | `false`                                                                                                                                                                                               | Store the Meshery Server database in a PersistentVolumeClaim. |
| persistence.claimName                           | string | `""`                                                                                                                                                                                                  | Name of the chart-managed database claim. Empty generates a name. |
| persistence.existingClaim                       | string | `""`                                                                                                                                                                                                  | Use this existing PersistentVolumeClaim in the release namespace instead of creating one. |
| persistence.size                                | string | `"5Gi"`                                                                                                                                                                                               | Requested size of the created claim. |
| persistence.storageClass                        | string | `""`                                                                                                                                                                                                  | StorageClass of the created claim. Empty uses the cluster's default. |
| podSecurityContext                              | object | `{}`                                                                                                                                                                                                  |  |
| probe.livenessProbe.enabled                     | bool | `false`                                                                                                                                                                                               |  |
| probe.readinessProbe.enabled                    | bool | `false`                                                                                                                                                                                               |  |
| rbac.nodes                                      | bool | `false`                                                                                                                                                                                               | Allow Meshery Server and adapters that share its ServiceAccount to get, list and watch nodes. |
| replicaCount                                    | int | `1`                                                                                                                                                                                                   |  |
| resources                                       | object | `{}`                                                                                                                                                                                                  |  |
| restartPolicy                                   | string | `"Always"`                                                                                                                                                                                            |  |
| securityContext                                 | object | `{}`                                                                                                                                                                                                  |  |
| service.annotations                             | object | `{}`                                                                                                                                                                                                  |  |
| service.port                                    | int | `9081`                                                                                                                                                                                                |  |
| service.target_port                             | int | `8080`                                                                                                                                                                                                | Meshery container port used by the Service and health probes. For a custom listener port, set `env.PORT` to the same value. |
| service.type                                    | string | `"LoadBalancer"`                                                                                                                                                                                      |  |
| serviceAccount.create                           | bool | `true`                                                                                                                                                                                                | Create the Meshery Server ServiceAccount. Set false to use an existing account named by serviceAccount.name. |
| serviceAccount.name                             | string | `"meshery-server"`                                                                                                                                                                                    | ServiceAccount Meshery Server runs as. When empty and create is true, it is named after the release (the fullname template). |
| testCase.enabled                                | bool | `false`                                                                                                                                                                                               |  |
| tolerations                                     | list | `[]`                                                                                                                                                                                                  |  |

## Setup Repo Info

```console
helm repo add meshery https://meshery.io/charts/
helm repo update

```

_See [helm repo](https://helm.sh/docs/helm/helm_repo/) for command documentation._

## Installing the Chart

To install the chart with the release name `meshery`:

```console
helm install meshery meshery/meshery --namespace meshery --create-namespace

```

## Upgrading the Chart

To upgrade an existing `meshery` deployment:

```console
# Upgrade with recommended settings for upgrades
helm upgrade meshery meshery/meshery --namespace meshery -f values-upgrade.yaml --wait --timeout 10m

# Or upgrade with default settings
helm upgrade meshery meshery/meshery --namespace meshery
```

See [HEALTHCHECKS.md](HEALTHCHECKS.md) for detailed information about health check configuration during upgrades.

## Uninstalling the Chart

To uninstall `meshery` helm release:

```console
helm uninstall meshery --namespace meshery

```

## Installing the Chart with one or more Meshery Adapters

Eg: For [Meshery Adapter for Istio](https://github.com/meshery/meshery-istio)
```console
helm install meshery meshery/meshery --set meshery-istio.enabled=true --namespace meshery --create-namespace
```

## Health Checks and Probes

Meshery implements Kubernetes-compliant health check endpoints for liveness and readiness probes:

- **Liveness Probe**: `/healthz/live` - Checks if Meshery server is alive and responsive
- **Readiness Probe**: `/healthz/ready` - Checks if Meshery is ready to accept traffic (includes capability validation)

### Default Probe Configuration

The chart includes pre-configured health checks with sensible defaults:

```yaml
probe:
  livenessProbe:
    enabled: true
    initialDelaySeconds: 80
    periodSeconds: 12
    failureThreshold: 4

  readinessProbe:
    enabled: true
    initialDelaySeconds: 10
    periodSeconds: 4
    failureThreshold: 4
```

### Monitoring Health Status

The Meshery Server image does not include `curl`, so port-forward to the pod and query the endpoint from your workstation:

```console
# Adjust the namespace and deployment name if Meshery was not installed with the defaults,
# and pick a different local port, here and in the curl URL, if 8080 is already in use on your workstation.
kubectl port-forward --namespace meshery deployment/meshery 8080:8080

# In another terminal
curl -s "http://localhost:8080/healthz/ready?verbose=1"
```

Example output:
```
[+]capabilities ok
[i]extension extension package found
healthz check passed
```

### Customizing Probes

For specific deployment scenarios, you can customize probe settings in your `values.yaml`:

```yaml
probe:
  # Enable startup probe for slow-starting containers (Kubernetes 1.18+)
  startupProbe:
    enabled: true
    periodSeconds: 10
    failureThreshold: 30  # Allow up to 5 minutes for startup

  livenessProbe:
    enabled: true
    initialDelaySeconds: 120  # Adjust based on your environment
    periodSeconds: 15
    failureThreshold: 5

  readinessProbe:
    enabled: true
    initialDelaySeconds: 20
    periodSeconds: 5
    failureThreshold: 4
```

### Documentation

For comprehensive guidance on health check configuration, including:
- Installation vs upgrade considerations
- Troubleshooting common issues
- Advanced configuration options
- Best practices

See the detailed [HEALTHCHECKS.md](HEALTHCHECKS.md) documentation.

## Additional Resources

- [Meshery Documentation](https://docs.meshery.io/)
- [Kubernetes Probes Documentation](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/)
- [GitHub Repository](https://github.com/meshery/meshery)
