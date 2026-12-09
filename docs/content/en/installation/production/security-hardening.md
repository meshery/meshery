---
title: Security Hardening
linkTitle: Security Hardening
description: >-
  Provider selection and disabling the Local Provider, RBAC and least privilege,
  pod and container security contexts, secret and kubeconfig handling, TLS on
  every channel including the Server-to-adapter gRPC path and the Broker,
  supply-chain integrity, namespace isolation, and extension trust for
  hardening Meshery in production.
categories: [installation]
weight: 50
aliases:
- /installation/production/security
- /installation/production/hardening
---

Meshery is a management plane with broad visibility into - and, when you use it
for lifecycle management, control over - the infrastructure it connects to. That
makes hardening it a priority. This page covers the controls that reduce
Meshery's attack surface and blast radius in production. Identity and provider
choices are covered separately in
[Authentication, Authorization & Identity]({{< ref "installation/production/authentication-and-identity.md" >}});
read both together.

{{% alert title="Start with identity" color="warning" %}}
The highest-impact security decision is to **preselect a Remote Provider** so
production never runs with the unauthenticated Local Provider, and so you
control which identity providers are accepted. How to configure that has its own
page:
[Authentication, Authorization & Identity]({{< ref "installation/production/authentication-and-identity.md" >}}).
How to **verify** it on a running deployment, and how to make an exposed Local
Provider impossible rather than merely discouraged, is
[the next section](#provider-selection-and-the-local-provider).
{{% /alert %}}

## Provider selection and the Local Provider

Provider selection is the one configuration choice that can switch off Meshery's
authentication and authorization **wholesale**. Every other control on this page
narrows what an authenticated deployment can do; this one decides whether the
deployment is authenticated at all. The control is decisive: pin `PROVIDER` to a
Remote Provider and the Local Provider is not hidden, it is never registered.

### What `PROVIDER` enforces

With `PROVIDER` set to a Remote Provider, Meshery Server enforces it at **boot**,
not per request:

- **Only that provider is registered.** Every other registration, the Local
  Provider included, is dropped before the server starts serving. The startup
  log records it: `PROVIDER is pinned to "cloud.meshery.io"; unregistering every
  other provider (including Local)`.
- **Client hints cannot override it.** The `meshery-provider` cookie, the
  matching header, and `?provider=` are ignored while a provider is pinned.
  `/api/providers` reports only the pinned provider, and
  `/api/provider?provider=Local` does not stick: the cookie is reset to the
  pinned provider.
- **A request that resolves to another provider is rejected** with `401`.
- **A misconfiguration fails closed.** A `PROVIDER` that matches no registered
  provider makes Meshery **refuse to start**, because falling back to the chooser
  would offer the unauthenticated Local Provider.

`PROVIDER` accepts either the name a remote publishes from `/capabilities`
(`Meshery`) or the host it is registered under (`cloud.meshery.io`). **Prefer the
host form.** The name form misses the provider-map lookup at boot and falls back
to a live `/capabilities` probe of every registered remote, so combined with
fail-closed startup it makes the server's start depend on the Remote Provider
being reachable at that moment. Both forms enforce the same pin.

Leaving `PROVIDER` unset is the shipped default in both the Helm chart
(`env.PROVIDER: ""`) and Docker Compose: the chooser is served, and the Local
Provider is on it. Pair the pin with a `PROVIDER_BASE_URLS` list limited to the
provider you intend to allow; the default in both registers seven remotes.

```bash
helm install meshery meshery/meshery --namespace meshery --create-namespace \
  --set env.PROVIDER=cloud.meshery.io \
  --set env.PROVIDER_BASE_URLS=https://cloud.meshery.io \
  --wait
```

Configuration detail, including the OAuth callback and re-pointing an existing
deployment, is in
[Preselecting the provider]({{< ref "installation/production/authentication-and-identity.md#preselecting-the-provider" >}}).

### Verify what is actually enforced

A values file records intent; these checks read what the running process does.
Each names what a healthy deployment emits and what a broken one emits.

**1. Confirm the Local Provider is not registered.** `/api/providers` is
unauthenticated by design (the chooser reads it), which makes it a convenient
external check:

```bash
curl -fsS https://meshery.example.com/api/providers | jq 'keys'
# Healthy: ["cloud.meshery.io"] - exactly one key, and it is not "Local".
# Broken:  "Local" present, or more than one key - the pin is not in force.
# Neither: a curl error (exit 22, 6, 7) says nothing about the pin; fix the URL.
```

**2. Confirm a stale cookie cannot switch back:**

```bash
curl -sS -D - -o /dev/null \
  -H 'meshery-provider: Local' \
  'https://meshery.example.com/api/provider?provider=Local' | grep -i '^set-cookie'
# Healthy: set-cookie: meshery-provider=cloud.meshery.io - the pinned provider.
# Broken:  meshery-provider=Local - the switch was honored.
# Neither: no output means no Set-Cookie came back; check the URL first.
```

The server also logs `ignoring provider switch to "Local"; PROVIDER is pinned to
"cloud.meshery.io"`.

**3. Confirm the pin survived deployment.** Empty output means the chooser, and
Local, are live:

```bash
kubectl get deploy meshery -n meshery -o \
  jsonpath='{.spec.template.spec.containers[?(@.name=="meshery")].env[?(@.name=="PROVIDER")].value}'
# Healthy: the provider you pinned, e.g. cloud.meshery.io.
# Broken:  empty output - PROVIDER is unset.
# Neither: NotFound means the Deployment or container has another name here.
```

Run the third check in CI against your rendered manifests, so a values change
that drops the pin fails the pipeline rather than the audit.

### These are deployment-time controls, not a runtime guard

The enforcement above happens once, at process start, and reads one input:

- **Nothing inspects exposure.** Meshery does not check its bind address,
  Service type, or whether an ingress fronts it before serving the Local
  Provider. There is no bind-address setting: the server listens on every
  interface, and confining it is your container or Kubernetes networking.
- **There is no warning.** A Local Provider served on a public address raises no
  banner and logs nothing.
- **The Local Provider is not defective.** It performs no authentication and is
  single-user by design, so Meshery can run with no external dependencies. The
  gap is that nothing in the product stops it being used outside that intent.

A pinned `PROVIDER` is a real control, but it holds only where it is set. That is
a property of your deployment pipeline, not a guarantee the product enforces.

### Make an exposed Local Provider impossible

In descending order of strength:

1. **Pin `PROVIDER` to a Remote Provider, with a single-entry
   `PROVIDER_BASE_URLS`.** This removes the Local Provider rather than hiding it,
   and fails closed on a typo. The rest are fallbacks for deployments that
   legitimately run Local.
2. **Do not expose a deployment that runs Local.** The chart defaults to
   `service.type: LoadBalancer`; an instance left on the chooser should be
   `ClusterIP`, reached by port-forward. Under Docker, publish to loopback:
   `-p 127.0.0.1:9081:9081`. With no bind-address option, the publish mapping and
   the Service type are the bind control.
3. **Restrict who can reach Meshery Server** with a NetworkPolicy that admits the
   API and UI port (`8080`) only from your ingress controller, and keep the
   ingress in front so TLS and any edge authentication apply:

   ```yaml
   apiVersion: networking.k8s.io/v1
   kind: NetworkPolicy
   metadata:
     name: meshery-server-ingress-only
     namespace: meshery
   spec:
     podSelector:
       matchLabels:
         app.kubernetes.io/name: meshery
     policyTypes:
       - Ingress
     ingress:
       # Nothing else in-cluster dials Meshery Server: MeshSync publishes to
       # NATS, the Server dials adapters, the Operator watches custom resources.
       # Adjust the selectors to your ingress controller.
       - from:
           - namespaceSelector:
               matchLabels:
                 kubernetes.io/metadata.name: ingress-nginx
             podSelector:
               matchLabels:
                 app.kubernetes.io/name: ingress-nginx
         ports:
           - protocol: TCP
             port: 8080
   ```

   **Check the policy against your cluster.** Two things decide whether it does
   what it says:

   - **Enforcement.** A CNI without NetworkPolicy support (kindnet, plain Flannel)
     silently ignores every policy on this page. A policy that selects no pods is
     equally inert: confirm `kubectl get pods -n meshery -l
     app.kubernetes.io/name=meshery` lists the Server. Where policy is not
     enforced, controls 1 and 2 are your real protection.
   - **Kubelet probes.** The chart's liveness and readiness probes `httpGet`
     port `8080` from the node. Kubernetes does not let a pod block its own node,
     so most CNIs let those probes through, but not all do. After applying, watch
     `kubectl get pods -n meshery -w` for a few minutes: if the Server goes
     `0/1` and restarts, your CNI filters node-sourced probes. Add a second
     rule admitting `8080/tcp` from an `ipBlock` of your node CIDRs.

   **An `ipBlock` for probes admits more than the kubelet.** A pod with
   `hostNetwork: true` carries its node's address on every CNI, so it is admitted
   too. On CNIs that allocate pod IPs from the node subnets (Amazon VPC CNI,
   Azure CNI in node-subnet mode), every ordinary pod in those subnets is
   admitted as well. Compare `kubectl get nodes -o wide` against
   `kubectl get pods -A -o wide` before treating such a rule as a boundary; where
   the ranges overlap, prefer a CNI-native "host" selector (Cilium's
   `fromEntities: host`). This caveat applies to every node-CIDR rule on this
   page.

   On a Local Provider deployment a widened rule reaches an API with no
   authentication at all, so there the answer is control 1 or 2, not a wider
   policy. Under a pinned provider, everything that carries data (designs,
   connections, credentials, kubeconfigs) sits behind a provider session; the
   routes that stay open include `/api/provider`, `/api/providers`, the health
   endpoints, and the login flow.
4. **Enforce the rule in your platform, since Meshery will not.** An admission
   policy (Kyverno, Gatekeeper) or pipeline check that **rejects any Meshery
   workload whose `PROVIDER` is empty or `Local` while an Ingress or
   `LoadBalancer` Service targets it** turns "we always pin the provider" from a
   convention into a control. It is the interlock the product does not have.

{{% alert title="Local Provider plus exposure is the one combination to forbid outright" color="warning" %}}
A deployment running the Local Provider behind an ingress has no authentication
and no authorization, and every cluster credential Meshery holds is available to
whoever reaches the URL. Treat "is `PROVIDER` pinned to a Remote Provider?" as a
release gate for any instance reachable by more than one person, and verify it
with the checks above rather than by reading configuration.
{{% /alert %}}

## Least-privilege RBAC

Meshery and its components act on Kubernetes through their ServiceAccounts.
Grant only what is needed.

- **Scope the ServiceAccount.** The Helm chart uses a `meshery-server`
  ServiceAccount. Bind it to the narrowest roles that still allow your intended
  use. A read-only/discovery deployment needs far less than one performing
  lifecycle management (create/update/delete) of workloads.
- **Enable node watching only where required.** The chart's `rbac.nodes`
  defaults to `false`. Some managed platforms (AKS, AWS, GCP) require permission
  to watch nodes for full discovery; enable `rbac.nodes: true` **only** on the
  clusters that need it rather than globally.
- **Know the operator-mode identities.** On clusters running Meshery
  Operator, the operator's `meshery-operator` ServiceAccount manages the
  Broker and MeshSync workloads (and the configmaps, secrets, and services
  those workloads need), and MeshSync reads the cluster through the
  read-only `meshery-meshsync-role`, which can list and watch every type but
  write nothing (`pods/exec` is opt-in via `meshsync.rbac.extraRules`). Until
  the chart's `meshsync.serviceAccount.dedicated` is on (it needs an operator
  release with `MESHSYNC_SERVICE_ACCOUNT` support), that role is bound to
  `meshery-operator`, which MeshSync runs as.
- **Separate duty by cluster.** In out-of-cluster and multi-cloud topologies,
  use a distinct, minimally scoped credential per managed cluster so a single
  compromised credential cannot reach every cluster. See
  [Multi-Cluster & Multi-Cloud]({{< ref "installation/production/multi-cluster-and-multi-cloud.md" >}}).
- **Review adapter permissions.** By default adapters share the Meshery
  ServiceAccount's permissions. If you deploy adapters, consider distinct,
  scoped ServiceAccounts (`serviceAccountNameOverride`) so an adapter does not
  inherit broader rights than it needs.

## Pod and container security context

The Helm chart leaves `podSecurityContext` and `securityContext` empty by
default so Meshery starts in permissive environments. For production, set them
explicitly to run as an unprivileged, locked-down workload:

```yaml
podSecurityContext:
  runAsNonRoot: true
  runAsUser: 1000
  fsGroup: 2000

securityContext:
  runAsNonRoot: true
  runAsUser: 1000
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop:
      - ALL
  seccompProfile:
    type: RuntimeDefault
```

Notes:

- **`readOnlyRootFilesystem: true`** requires that Meshery's writable data
  folder is a mounted, writable volume. Ensure the data directory
  (`USER_DATA_FOLDER`, default under the app user's home) is backed by a
  writable mount so the read-only root does not break the on-disk cache.
- Validate the chosen UID/GID against the image and your `fsGroup` so the cache
  directory is writable.
- Apply equivalent hardening to the **Meshery Operator** (its chart also exposes
  `podSecurityContext`/`securityContext`).

These settings align Meshery with restricted Pod Security Standards. Where you
enforce Pod Security admission, target the **restricted** profile and test
startup.

## Secrets and kubeconfig handling

Meshery's most sensitive inputs are the credentials it uses to reach clusters
and providers.

- **kubeconfig.** For out-of-cluster deployments, Meshery reads Kubernetes
  configuration from `KUBECONFIG_FOLDER` (default `~/.kube`). Mount kubeconfig
  from a Kubernetes Secret rather than baking it into an image, restrict its
  file permissions, and scope each context's credential to least privilege.
  Prefer short-lived or provider-issued credentials where your platform supports
  them.
- **In-cluster credentials.** When Meshery runs in-cluster and manages its own
  cluster, it can use the in-cluster ServiceAccount rather than a kubeconfig
  file - one fewer long-lived secret to manage.
- **Provider and OAuth secrets.** Keep Remote Provider configuration and any
  client secrets in Kubernetes Secrets (or an external secrets manager), not in
  plaintext values files committed to source control.
- **`imagePullSecrets`.** If you mirror images to a private registry, supply
  pull secrets via the chart rather than node-level credentials.

{{% alert title="Don't commit secrets to values.yaml" color="warning" %}}
Keep non-secret configuration in version-controlled Helm values, but source
secrets (kubeconfig, provider client secrets, pull secrets) from Kubernetes
Secrets or an external secrets manager. This keeps your GitOps-friendly
configuration safe to store and share.
{{% /alert %}}

## TLS everywhere

Meshery terminates TLS where you put it in front, and verifies TLS on the
channels it opens to the Kubernetes API server and the Remote Provider. Two
channels that are cluster-internal by default, the Broker and the
Server-to-adapter gRPC path, are **not encrypted** today, and both have
mitigations you can apply now. They stop being internal the moment you
deliberately expose them, so know which channel is which before you draw your
network boundary.

| Channel | Encrypted in transit | Authenticated | Where it is covered |
| :--- | :--- | :--- | :--- |
| Browser / `mesheryctl` → Meshery Server | Only where you terminate TLS at an ingress; the chart's default `LoadBalancer` Service serves plain HTTP | Yes - provider session | [Below](#channels-you-already-terminate-and-verify) |
| Meshery Server → Remote Provider | Yes - HTTPS on `443` | Yes - provider token | [Below](#channels-you-already-terminate-and-verify) |
| Meshery Server → Kubernetes API server | Yes - as configured by the kubeconfig or the in-cluster ServiceAccount | Yes | [Below](#channels-you-already-terminate-and-verify) |
| Meshery Server / MeshSync → Broker (NATS `4222/tcp`) | **No** | **Yes - token auth, on by default** | [Securing the Broker channel](#securing-the-broker-channel) |
| Meshery Server → Adapters (gRPC, `10000/tcp`+) | **No** | **No** - no client or server certificate | [The Server-to-adapter channel](#the-server-to-adapter-channel) |

### Channels you already terminate and verify

- **User-facing traffic.** Terminate TLS at the ingress so browsers use
  `https://` and `wss://`. See
  [Networking & Connectivity]({{< ref "installation/production/networking-and-connectivity.md" >}}).
  To issue and renew the ingress certificate automatically, see
  [Managing certificates with cert-manager](#managing-certificates-with-cert-manager).
- **Provider egress.** Communication with the Remote Provider is over HTTPS
  (`443`). Do not disable certificate verification or route it through an
  intercepting proxy that breaks trust.
- **The Kubernetes API server.** Meshery reaches each cluster over the API
  server's own TLS, using the kubeconfig context or the in-cluster
  ServiceAccount. Confirm no context you hand Meshery sets
  `insecure-skip-tls-verify: true`, and that each one pins the cluster's
  `certificate-authority-data`.
- **Bring your own certificate management.** Meshery does not operate a
  certificate authority and does not rotate certificates for you. In
  production, supply certificates from the certificate management
  infrastructure your organization already runs (cert-manager, a cloud
  provider's certificate service, or an enterprise PKI) and reference the
  resulting Kubernetes Secret from Meshery's ingress.
- **Avoid the playground/insecure shortcuts in production.** Development helpers
  that relax security (for example insecure tracing endpoints) belong in
  non-production only.

### Managing certificates with cert-manager

[cert-manager](https://cert-manager.io/) issues certificates as Kubernetes
resources and renews them before they expire, writing the result to a Secret
that your ingress consumes. This is the recommended way to keep the Meshery
ingress certificate current.

The example below is also available as a Meshery Design in the
[Meshery Catalog](https://cloud.meshery.io/catalog/content/catalog/b304db7a-0d0d-4a4b-8e1d-cf6d578229d7). Replace the placeholder host,
issuer, and ingress class with values for your environment.

**1. Install cert-manager.** Skip this if your cluster already runs it.

```bash
helm repo add jetstack https://charts.jetstack.io
helm repo update
helm install cert-manager jetstack/cert-manager \
  --namespace cert-manager --create-namespace \
  --set crds.enabled=true
kubectl -n cert-manager rollout status deployment/cert-manager-webhook
kubectl -n cert-manager rollout status deployment/cert-manager-cainjector
```

The webhook can be running before cainjector has populated its CA bundle, so
the first resources you create may be rejected. If that happens, wait a moment
and retry. With the [`cmctl`](https://cert-manager.io/docs/reference/cmctl/)
CLI, `cmctl check api --wait=2m` blocks until the cert-manager API is ready.

**2. Create an issuer.** Use the issuer that matches your environment.

| Environment | Issuer | Notes |
| ----------- | ------ | ----- |
| Production | ACME (for example Let's Encrypt) | Publicly trusted, so clients need no extra configuration |
| Production | Your enterprise CA | Clients do not trust it automatically. Distribute the CA root certificate to the trust store of every client that connects to Meshery, or they will reject the ingress certificate |
| Development and test | Self-signed CA, as in the example below | Clients must be configured to trust the CA |

The `meshery-ca` Certificate below is created in the `cert-manager` namespace,
which is cert-manager's default cluster resource namespace. If you installed
cert-manager with a custom `--cluster-resource-namespace`, create it in that
namespace instead, or the `meshery-ca-issuer` ClusterIssuer cannot find the
signing Secret.

```yaml
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: meshery-selfsigned
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: meshery-ca
  namespace: cert-manager
spec:
  isCA: true
  commonName: meshery-ca
  secretName: meshery-ca
  duration: 87600h    # 10 years; a short-lived CA breaks trust when it rotates
  renewBefore: 8760h  # renew 1 year before expiry
  privateKey:
    algorithm: ECDSA
    size: 256
    rotationPolicy: Never  # keep the CA key stable across renewals
  issuerRef:
    name: meshery-selfsigned
    kind: ClusterIssuer
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: meshery-ca-issuer
spec:
  ca:
    secretName: meshery-ca
```

**3. Request the ingress certificate.** cert-manager writes the signed
certificate and key to the Secret named in `secretName`.

The `issuerRef` below points at `meshery-ca-issuer`, the self-signed CA from
the development and test example. In production, set both the `name` and
`kind` in `issuerRef` to match the ACME or enterprise issuer you created in
step 2 instead. Create the `Certificate` in the namespace of the ingress
that will use it, because the ingress reads the Secret from its own
namespace: use a `ClusterIssuer`, or a namespaced `Issuer` in that same
namespace.

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: meshery-tls
  namespace: meshery
spec:
  secretName: meshery-tls
  dnsNames:
    - meshery.example.com
  duration: 2160h    # 90 days
  renewBefore: 720h  # renew 30 days before expiry
  issuerRef:
    name: meshery-ca-issuer
    kind: ClusterIssuer
```

**4. Reference the Secret from the ingress.** If you already have a Meshery
ingress (for example one created by the Helm chart), do not apply the manifest
below. Instead, add the host and Secret to the `tls` list of your existing
ingress (update the matching entry if one already exists for this host), so
you do not end up with two ingresses for the same host. The manifest is for
deployments that have no ingress yet. Set the backend service name and port to match your
deployment.

If your existing ingress is annotated for cert-manager (for example with
`cert-manager.io/cluster-issuer`), cert-manager's ingress-shim may already own
the `meshery-tls` Certificate. Keep a single owner for the Certificate and its
`issuerRef`: either the ingress annotation or the `Certificate` from step 3,
not both.

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: meshery
  namespace: meshery
spec:
  ingressClassName: nginx
  tls:
    - hosts:
        - meshery.example.com
      secretName: meshery-tls
  rules:
    - host: meshery.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: meshery
                port:
                  number: 9081
```

**5. Verify.**

```bash
kubectl -n <ingress-namespace> get certificate meshery-tls
kubectl -n <ingress-namespace> describe certificate meshery-tls
```

Replace `<ingress-namespace>` with the namespace you created the `Certificate`
in, which is the namespace of your ingress (`meshery` in this example).

The certificate is ready when `READY` is `True`. That confirms cert-manager
issued it, not that the ingress is serving it. Check the certificate that
clients actually receive, and confirm the expected issuer and expiry date:

```bash
curl -vI https://meshery.example.com 2>&1 | grep -E "issuer:|expire date:"
# or
openssl s_client -connect meshery.example.com:443 -servername meshery.example.com </dev/null 2>/dev/null \
  | openssl x509 -noout -issuer -enddate
```

With the self-signed example, `curl` rejects the certificate unless it trusts
the CA. Add `--cacert` with the CA certificate, or `-k` for this check only.

cert-manager renews the certificate automatically once it is inside the
`renewBefore` window. Most ingress controllers reload the updated Secret
without a restart; verify that yours does, or reload it after renewal.

### The Server-to-adapter channel

[Meshery Adapters]({{< ref "concepts/architecture/adapters.md" >}}) are optional,
and the default posture is already narrow: the Helm chart ships every adapter
subchart **disabled**, and each adapter's Service is `ClusterIP` with its
`ingress` block off, so nothing outside the cluster can reach an adapter port. If
you run no adapters, this channel does not exist in your deployment.

Where you do run adapters, be precise about what the channel is:

- **It is plaintext, and that is not configurable.** Meshery Server dials each
  adapter with gRPC insecure transport credentials. There is no TLS option, no
  mutual TLS, and no verification of the adapter's identity: the Server talks to
  whatever answers on the address in `ADAPTER_URLS`.
- **It carries cluster credentials, not just operation declarations.** When
  Meshery dispatches a design component to an adapter, the request includes the
  **full kubeconfig generated for each selected Kubernetes context**, credential
  and all. The same is true of adapter operations invoked from the UI. The
  request carries the kubeconfigs for *every* context selected for the
  operation, not only the one the adapter acts on.

Anything able to observe this channel, or to impersonate an adapter on it,
obtains working credentials to the clusters Meshery manages. There is no
transport-security option to enable in Meshery today, and no tracking issue yet
for adapter mTLS. What follows reduces the exposure, in order of effect:

1. **Do not enable adapters you do not use.** Every adapter subchart is disabled
   by default, so no adapter runs until you enable one. The cheapest mitigation
   is an absent channel.
2. **Keep adapters co-located with Meshery Server**, in the same namespace and
   cluster. Never point `ADAPTER_URLS` at an address that leaves the cluster or
   host network, never front an adapter with an ingress, and leave each adapter
   Service at `ClusterIP`.
3. **Restrict adapter ports to Meshery Server with NetworkPolicy.** Adapter pods
   carry the adapter's chart name in `app.kubernetes.io/name`; Meshery Server's
   pods carry `app.kubernetes.io/name: meshery`. List the adapters you actually
   run:

   ```yaml
   apiVersion: networking.k8s.io/v1
   kind: NetworkPolicy
   metadata:
     name: meshery-adapters-from-server-only
     namespace: meshery
   spec:
     podSelector:
       matchExpressions:
         - key: app.kubernetes.io/name
           operator: In
           values:           # keep only the adapters you run
             - meshery-istio        # 10000
             - meshery-linkerd      # 10001
             - meshery-consul       # 10002
             - meshery-nsm          # 10004
             - meshery-traefik-mesh # 10006
             - meshery-kuma         # 10007
             - meshery-cilium       # 10012
     policyTypes:
       - Ingress
     ingress:
       # Meshery Server is the only caller of an adapter port.
       - from:
           - podSelector:
               matchLabels:
                 app.kubernetes.io/name: meshery
         ports:
           - protocol: TCP
             port: 10000
             endPort: 10012
   ```

   `endPort` needs a CNI that supports port ranges; otherwise list the ports you
   run individually. If Meshery Server runs **out-of-cluster**, the pod selector
   will not match it: use an `ipBlock` for its source address. These label
   values hold for the adapter charts vendored in this repository; for adapters
   deployed another way, match on the labels in
   `kubectl get pod <adapter> -n meshery --show-labels`.

   Verify the selector before you verify connectivity, because a policy that
   selects nothing looks exactly like a working one:

   ```bash
   kubectl get pods -n meshery -l app.kubernetes.io/name=meshery-istio
   # Healthy: the adapter pod is listed - the selector matches something.
   # Broken:  "No resources found" - that value restricts nothing.
   # Neither: repeat per adapter you listed; adapters you do not run will miss.
   ```

   Then confirm a design deploy still reaches the adapter. The adapter charts
   ship their probes disabled; if you enable them, a policy that selects the pod
   may deny the node-sourced probe on some CNIs. See
   [the node-CIDR caveat](#make-an-exposed-local-provider-impossible), and prefer
   leaving the probes off, because on this channel an `ipBlock` admits more than
   the kubelet.
4. **Encrypt the channel with a mesh you already run.** Meshery does not
   originate TLS here, but a service mesh sidecar will wrap it. If the Meshery
   namespace is in a mesh, strict mTLS there (for example Istio's
   `PeerAuthentication` in `STRICT` mode) gives the adapter channel encryption
   *and* peer authentication today, with no change to Meshery.
5. **Shrink what the channel carries.** Deploying with only the contexts you need
   selected puts fewer credentials on the wire. Pair that with least-privilege,
   short-lived per-cluster credentials, as in
   [Secrets and kubeconfig handling](#secrets-and-kubeconfig-handling) and
   [Least-privilege RBAC](#least-privilege-rbac).

{{% alert title="A NetworkPolicy is not encryption" color="warning" %}}
Steps 1 to 3 control **who may open a connection**. They do not protect the bytes
once it is open. A compromised node, a host-network pod, an unencrypted CNI
overlay, or anyone who can capture packets in the cluster can still read a
kubeconfig off this channel. Only step 4 closes that gap today. Until Meshery
supports mTLS on the adapter channel natively, treat every node that can see
pod-to-pod traffic in the Meshery namespace as able to see your cluster
credentials, and scope those credentials accordingly.
{{% /alert %}}

<a id="broker-exposure-risk"></a>

## Securing the Broker channel

### Broker authentication is already on, by default

**You do not have to configure broker authentication, and there is no
"unauthenticated broker" mode to disable.** With
[MeshSync in operator mode]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#meshsync-deployment-modes" >}}),
the Meshery Operator's broker reconciler creates the `meshery-nats-auth` Secret
with a freshly generated token **before** the NATS StatefulSet starts, on every
reconcile. It never replaces an existing token, so the token stays stable rather
than rotating and dropping client connections. NATS is rendered with
`authorization { token: … }`, sourced from that Secret by `secretKeyRef`.

Both clients get the token without it crossing the network:

- **MeshSync.** The Operator republishes the token into MeshSync's namespace,
  mirroring the Secret when the broker runs in a different namespace, and
  delivers it by `secretKeyRef`.
- **Meshery Server.** It reads the token from the Secret and refuses to connect
  without it: an empty token is treated as "the Operator has not finished
  provisioning yet", and the next connect cycle retries. Tokenless brokers are
  not supported.

The default MeshSync mode is **embedded**, which runs discovery in-process with
no NATS broker at all; in that mode this channel does not exist. In operator
mode, confirm the control is present:

```bash
kubectl get secret meshery-nats-auth -n meshery
# Healthy: the Secret is listed, TYPE Opaque, DATA 1.
# Broken:  NotFound in operator mode - the Operator has not provisioned a token.
# Neither: NotFound in embedded mode (the shipped default) is correct, not a
#          finding - there is no NATS broker to authenticate to.
```

Token provisioning arrived in Meshery Operator `v1.0.0`. If that Secret is
missing on a long-lived operator-mode deployment, you are on an older Operator;
upgrade it rather than working around it. See
[How Meshery Server manages Meshery Operator]({{< ref "installation/upgrades/index.md#how-meshery-server-manages-meshery-operator" >}}).

### The broker is not exposed by default, and usually never needs to be

The Helm chart does not deploy the broker. `charts/meshery-broker` renders a
single `Broker` custom resource whose entire spec is `version`, `service` and
`size`, and the Meshery Operator reconciles it into the NATS StatefulSet and
Services. With `spec.service.type` unset, the broker stays `ClusterIP`, so
`4222/tcp` is not reachable from outside the cluster.

An out-of-cluster Meshery Server does **not** require you to change that. It
establishes a self-healing port-forward to the NATS pod through the Kubernetes
API server, binds it to `127.0.0.1`, and connects NATS over it, so the broker
session travels inside the API server's authenticated TLS connection. The
forward is on by default out-of-cluster, skipped in-cluster, and disabled with
`MESHERY_MANAGED_BROKER_PORTFORWARD=false`. The kubeconfig credential needs
`create` on `pods/portforward` in the broker's namespace. See
[Managed port-forward]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#managed-port-forward-automatic" >}}).
An in-cluster Server managing **remote** clusters gets no port-forward for them,
so each remote broker must be reachable directly; see
[exposing the broker deliberately](#exposing-the-broker-deliberately).

**Leaving the broker cluster-internal is the strongest broker hardening
available today, and it is the default.**

### What is missing: transport encryption

There is no TLS anywhere in the broker path: not in the `Broker` custom
resource definition, not in the Operator's reconciler, and not in the NATS
manifests it applies. The token authenticates the client, but the token itself
and all MeshSync payloads (your clusters' resource inventory) cross the wire in
plaintext.

Enabling TLS needs a `BrokerSpec` API change in meshery-operator, reconciler
work to issue, mount and rotate certificates, client-side trust in Meshery
Server and MeshSync, and only then a chart value. It is tracked in
[meshery/meshery#21444](https://github.com/meshery/meshery/issues/21444), with
the explicit requirement that a default install must not get harder.

### Constrain the path in the meantime

Restrict the broker's client port to its legitimate clients. NATS pods carry the
upstream chart's labels; the Operator labels MeshSync with `app: meshery` and
`component: meshsync`. This policy is for a **cluster-internal** broker, the
default topology:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: meshery-broker-clients-only
  namespace: meshery
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: nats
      app.kubernetes.io/instance: meshery-nats
  policyTypes:
    - Ingress
  ingress:
    # Rule 1 - the client port: Meshery Server and MeshSync, same namespace.
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: meshery   # Meshery Server, in-cluster
        - podSelector:
            matchLabels:
              app: meshery
              component: meshsync               # MeshSync, labeled by the Operator
      ports:
        - protocol: TCP
          port: 4222
    # Rule 2 - the monitoring port, from any source; see below for why.
    - ports:
        - protocol: TCP
          port: 8222
    # Rule 3 - only for a clustered Broker (spec.size > 1): NATS route traffic
    # between the broker's own pods.
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: nats
              app.kubernetes.io/instance: meshery-nats
      ports:
        - protocol: TCP
          port: 6222
```

Delete rule 3 for a single-replica broker. Three situations change rule 1:

- **MeshSync in another namespace.** A bare `podSelector` matches only the
  policy's own namespace. Pair the MeshSync selector with a `namespaceSelector`
  for its namespace, or its connection is denied.
- **A directly exposed broker.** Its client, the Meshery Server managing that
  cluster from elsewhere, is not a pod in this namespace. Replace its entry with
  an `ipBlock` for the Server's egress address, and keep
  `loadBalancerSourceRanges` in place as well (see below).
- **An out-of-cluster Server using the managed port-forward** needs no rule at
  all. The kubelet relays the forward into the NATS pod's own network namespace,
  so the connection arrives as loopback and never crosses the pod boundary a
  NetworkPolicy filters. Do not add an `ipBlock` for it: it would admit every
  node-sourced address on the client port while fixing nothing.

**Why rule 2 admits any source.** Selecting a pod with `policyTypes: [Ingress]`
isolates it, so a port left out of every rule is denied. `8222` has several
callers that no one selector can express:

- **MeshSync, in operator mode** (a hard requirement): it GETs `/connz` on
  `8222` as a pre-connection check, before creating its NATS client, and refuses
  to start if that never succeeds. This holds on every CNI.
- **The kubelet** (a hard requirement where your CNI applies policy to
  node-sourced traffic): all three NATS probes `httpGet` the monitor port, and
  no `podSelector` matches a node. Where the CNI filters them, omitting `8222`
  CrashLoops the StatefulSet. Whether yours does is the same question as for the
  [Meshery Server policy](#make-an-exposed-local-provider-impossible).
- **Meshery Server** (a soft requirement): its broker and MeshSync status checks
  also GET `/connz`. Denying it does not break status, because a live data
  connection on `4222` promotes both to `Connected`, but it silently removes one
  of the two inputs status rests on.

For a cluster-internal broker, an empty `from` on rule 2 is the recommended
default: `8222` is monitoring-only. If you narrow it anyway, the admitted set
must cover MeshSync's pod (its pod CIDR or a `podSelector`), the node CIDRs where
probes are filtered, and Meshery Server. Narrowing to node CIDRs alone can break
MeshSync, and it does so latently: a running MeshSync keeps working and fails at
its next restart. The [node-CIDR caveat](#make-an-exposed-local-provider-impossible)
applies to any such `ipBlock`.

Verify both halves after applying:

```bash
# 1. The probes still pass. A denied probe takes ~30s to show as NotReady and
#    ~90s to restart the container, so wait before reading.
sleep 120
kubectl get pods -n meshery \
  -l app.kubernetes.io/name=nats,app.kubernetes.io/instance=meshery-nats
# Healthy: the pod is listed, READY 2/2, STATUS Running, RESTARTS not climbing.
# Broken:  READY drops to 1/2, or RESTARTS climbs - the probes are being denied.
# Neither: "No resources found" means the broker is not deployed here (embedded
#          MeshSync mode) or the pod lacks both labels; the policy selects
#          nothing and restricts nothing.

# 2. Both clients are connected. Read the broker's own connection list.
kubectl port-forward -n meshery svc/meshery-nats 8222:8222 &
pf=$!
for _ in $(seq 30); do
  curl -fsS --max-time 2 localhost:8222/connz >/dev/null 2>&1 && break
  kill -0 "$pf" 2>/dev/null || break
  sleep 1
done
curl -fsS --max-time 5 localhost:8222/connz | jq -r '.connections[].name'
kill "$pf" 2>/dev/null
# Healthy: both "meshery-server" and "meshsync" appear.
# Broken:  the client the policy cut off is missing from the list.
# Neither: a curl error with no names says nothing about the policy - the
#          forward never came up, or the broker is unhealthy; go back to check 1.
```

Read a connection that is present, never the absence of an error line: the NATS
handler logs only on disconnect, reconnect and close. In the UI, the equivalent
signal is the connection's **Broker status reaching `Connected`**. Do **not** read
the `broker_networking`
[diagnostic]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#diagnostics" >}})
as evidence of liveness: it only describes which transport is in use.

<a id="exposing-the-broker-deliberately"></a>

### Exposing the broker deliberately

If your topology requires a directly reachable broker (you disabled the managed
port-forward, or an in-cluster Server manages remote clusters), expose it on the
`Broker` custom resource:

```yaml
apiVersion: meshery.io/v1alpha1
kind: Broker
metadata:
  name: meshery-broker
  namespace: meshery
spec:
  size: 1
  service:
    type: LoadBalancer
    annotations:
      # Cloud-specific: keep the load balancer on the private network.
      service.beta.kubernetes.io/aws-load-balancer-internal: "true"
    loadBalancerSourceRanges:
      - 203.0.113.10/32   # Meshery Server's egress address, not 0.0.0.0/0
```

- `loadBalancerSourceRanges` and `loadBalancerClass` are `LoadBalancer`-only; the
  custom resource definition rejects them on other Service types. Every
  `spec.service` field is reconcilable in place, so the Operator updates the live
  Service and reconnects MeshSync without recreating pods.
- **Prefer private connectivity** (VPC peering, private link, an internal load
  balancer, or a VPN) over a public address with an allow-list. Use
  `spec.service.externalEndpointOverride` to pin the advertised `host:port` when
  a gateway or NAT sits in front.
- **The monitoring port travels with the client Service.** `meshery-nats`
  publishes both `4222/tcp` and `8222/tcp`, and the NATS monitoring endpoints
  (`/varz`, `/connz`) are not authenticated. Exposing the Service exposes them
  too: cover both ports in your source ranges and firewall rules, and never put
  the broker behind a public ingress.

For the full set of `Broker` knobs, see
[Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}}).

{{% alert title="What source ranges do not do" color="warning" %}}
Source ranges, security groups and NetworkPolicy decide **who may connect**. They
do not encrypt anything. Until
[#21444](https://github.com/meshery/meshery/issues/21444) lands, assume any
network the broker traffic crosses can read both the NATS token and the MeshSync
payloads on it. Keep that path inside a boundary you trust: the cluster itself,
the API-server port-forward, a private link, or a mesh mTLS overlay in the
Meshery namespace.
{{% /alert %}}

## Remote URL imports

Meshery Server accepts HTTP and HTTPS URLs for design, filter, and pattern
imports. It refuses connections to restricted IP ranges, including loopback,
private, link-local, NAT64 (`64:ff9b::/96`, `64:ff9b:1::/48`), 6to4
(`2002::/16`), discard-only (`100::/64`), and cloud metadata addresses. The
address check applies to each connection, including redirects. Filter and
pattern fetches allow at most five redirects; design URL imports stop redirect
chains at ten. The server reads at most 10 MiB from a response. Design URL
imports have a 60-second request timeout; filter and pattern URL fetches have a
30-second timeout. These limits apply to server-side imports; they do not
replace an egress policy for controlling which public hosts the Server can
reach.

See [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}})
and [Envoy WASM Filter Management]({{< ref "guides/infrastructure-management/filter-management.md" >}})
for the import workflows.

## Namespace isolation and multi-tenancy

- **Dedicated namespace.** Deploy Meshery into its own namespace (for example
  `meshery`) so RBAC, network policies, quotas, and Pod Security admission apply
  cleanly and Meshery's components are isolated from unrelated workloads.
- **Resource quotas and limits.** Apply `ResourceQuota`/`LimitRange` to the
  namespace so a discovery surge cannot starve neighbors (and pair with the
  sizing guidance in
  [Infrastructure, Sizing & Performance]({{< ref "installation/production/infrastructure-sizing-and-performance.md" >}})).
- **Tenant boundaries.** Use Meshery's organizations, workspaces, and
  environments (provided through a Remote Provider) to separate teams logically,
  and back that with per-cluster credential scoping for hard isolation.

## Supply-chain integrity

- **Pin image provenance.** Pull Meshery images from trusted registries. The
  chart defaults to the `stable-latest` tag with `pullPolicy: Always`; for
  production, pin to a **specific, immutable version tag (or an image digest,
  `sha256:…`)** so deployments are reproducible and auditable, and so an upstream
  tag move cannot silently change what you run. A digest is the strongest
  guarantee, since tags can in principle be reassigned.
- **Mirror to a private registry** in regulated or air-gapped environments and
  scan images as part of your pipeline. Meshery's published
  [security vulnerabilities]({{< ref "project/security-vulnerabilities.md" >}}) and release notes
  help you track fixes.
- **In-cluster components ship pinned, and stay pinnable.** Meshery Server
  installs the `meshery-operator` chart only at a version the chart repository
  publishes - validated against the published index before Helm is called,
  never a moving tag, and never a release candidate chosen automatically - and
  the Operator in turn deploys MeshSync and the Broker at pinned releases with
  pull policies to match, rather than off a `stable-latest` channel. All three
  versions remain yours to choose. For the Operator chart, set
  `operator.version` on the connection; an explicit pin is honored exactly and
  refused loudly if it names an unpublished or moving version (see
  [How Meshery Server manages Meshery Operator]({{< ref "installation/upgrades/index.md#how-meshery-server-manages-meshery-operator" >}})).
  For MeshSync and the Broker, set `spec.version` on the cluster's `MeshSync`
  and `Broker` custom resources - the Operator honors each with a rollout (see
  [Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}})).
- **Verify the chart source.** Install from the official
  [Meshery Helm chart]({{< ref "installation/kubernetes/helm.md" >}}) and review values you
  override.

## Trusting an extension

Meshery is extensible by design. [Adapters]({{< ref "extensions/adapters/_index.md" >}}),
[Providers]({{< ref "reference/extensibility/providers/index.md" >}}),
[models and integrations]({{< ref "extensions/models/_index.md" >}}), and
[UI extension points]({{< ref "reference/extensibility/ui.md" >}}) are how a deployment
grows past the core platform. See the
[Extensibility reference]({{< ref "reference/extensibility/_index.md" >}}) for the full set
of extension points and [meshery.io/extensions](https://meshery.io/extensions) for what is
available.

Extensibility is a capability, not a sandbox.

{{% alert title="Enabled extensions are trusted code" color="warning" %}}
**Every extension you enable runs inside your deployment's trust boundary.** Meshery
provides no sandbox, no privilege separation, and no capability restriction between an
extension and itself. Enabling an extension is a trust decision of the same magnitude as
granting Meshery its cluster credentials, and it deserves the same scrutiny.
{{% /alert %}}

### What each extension point can reach

| Extension point | Where it runs | What it can reach |
| :--- | :--- | :--- |
| **Provider extension package, server plugin** | In-process inside Meshery Server, as a native Go plugin | The Meshery datastore, the Broker connection, the MeshSync channel, the Kubernetes connection tracker, and the ability to serve its own HTTP routes under `/api/provider/extension/server/` |
| **Provider extension package, UI components** | In the browser, inside Meshery UI's own origin and JavaScript context | The DOM, the session cookie, and any API the signed-in user is able to call |
| **[Adapters]({{< ref "extensions/adapters/_index.md" >}})** | A separate process, reached from Meshery Server over gRPC | The managed cluster, using the adapter's own credentials. By default adapters share the `meshery-server` ServiceAccount, so an adapter inherits the Server's Kubernetes reach |
| **[Remote Provider]({{< ref "reference/extensibility/providers/index.md" >}})** | An external service you select | Identity, authorization, and durable persistence for the entire deployment. It also names the extension package that Meshery downloads and loads |
| **[Models and integrations]({{< ref "extensions/models/_index.md" >}})** | Registry data inside Meshery Server | The component and relationship definitions Meshery designs and deploys from |
| **[Build-time content]({{< ref "reference/extensibility/build-time.md" >}})** | Baked into your container image | Whatever the image can reach, and it is present before Meshery starts |

The first two rows are the ones most often underestimated. A provider extension package is
not configuration; it is code, and it runs with the privileges of the process that loads
it.

### How a provider extension package is delivered

Understanding the delivery path is what makes the trust decision concrete:

1. **The provider's capabilities document names the package.** After you sign in, the
   Remote Provider returns a capabilities document that carries the package URL and
   version, along with the extension points to wire up.
2. **Meshery downloads and extracts it.** The package is a `.tar.gz`/`.tgz` archive,
   extracted under `~/.meshery/provider/<provider-name>/<package-version>`. Downloads occur
   at login and on capability refresh.
3. **UI components are served to Meshery UI** from that package and load into the same
   browser origin and JavaScript context as Meshery UI itself.
4. **A server plugin, if the package contains one, is loaded into Meshery Server** and its
   entry point is handed the database handler, the Broker connection, the MeshSync channel,
   and the Kubernetes connection tracker.

Two consequences follow directly, and both are operationally relevant:

- **Selecting a Remote Provider is the trust decision.** The package origin comes from the
  provider you chose, so vetting the provider is what vets the code. Prefer first-party and
  maintained providers, and treat adding an unfamiliar provider as you would adding an
  unfamiliar binary to a production host. This is a further reason to preselect a provider
  with `PROVIDER` rather than leaving the choice to whoever signs in first. See
  [Authentication, Authorization & Identity]({{< ref "installation/production/authentication-and-identity.md" >}})
  and
  [Recommended Production Deployment Settings]({{< ref "reference/extensibility/providers/index.md#recommended-production-deployment-settings" >}}).
- **A loaded server plugin stays loaded for the life of the process.** Go plugins cannot be
  unloaded, so removing or rolling back a server-side extension means restarting Meshery
  Server, not just changing a setting.

### Before you enable an extension

Answer these before an extension reaches production, and record the answers where your
change management can find them later:

- [ ] **Who publishes it, and are they someone you would grant cluster credentials?** That
      is the equivalent level of trust.
- [ ] **Is it maintained?** Check recent releases, open security issues, and whether the
      publisher has a disclosure process.
- [ ] **Does it need a server-side plugin, or only UI components?** UI-only extensions carry
      a smaller blast radius than in-process server plugins.
- [ ] **What version are you pinning to,** and can you reproduce that exact package later?
- [ ] **What new egress does it introduce,** and is that egress allowed by your network
      policy? See
      [Networking & Connectivity]({{< ref "installation/production/networking-and-connectivity.md" >}}).
- [ ] **Has it been reviewed against the Meshery version you run?** Extension and platform
      versions move independently; see
      [Ensuring Extension Compatibility]({{< ref "reference/extensibility/verify-compatibility.md" >}}).
- [ ] **Do you actually need it enabled?** The cheapest hardening is not enabling what you
      will not use.

### Constraining what an extension can do

Meshery cannot restrict an extension's privileges once it is loaded, so the controls
available to you are about **what gets loaded, from where, and what the surrounding
environment permits**:

- **Pin the extension package.** Set `SKIP_DOWNLOAD_EXTENSIONS=true` to stop Meshery
  downloading and refreshing provider extension packages. Existing packages still load, so
  this pins you to a package you have already vetted rather than accepting whatever the
  provider publishes next. See
  [SKIP_DOWNLOAD_EXTENSIONS]({{< ref "reference/extensibility/providers/index.md#skip_download_extensions" >}}).
- **Pin the capabilities document.** `PROVIDER_CAPABILITIES_FILEPATH` loads capabilities
  from a local file instead of the provider's endpoint, which fixes the extension set for a
  deployment. Use it deliberately: it pins capabilities rather than tracking the provider's
  current set. See
  [PROVIDER_CAPABILITIES_FILEPATH]({{< ref "reference/extensibility/providers/index.md#provider_capabilities_filepath" >}}).
- **Pre-package for air-gapped and regulated environments.** Ship a reviewed extension
  package in your own container image with
  [build-time extensibility]({{< ref "reference/extensibility/build-time.md" >}}), so what runs
  is what your pipeline approved.
- **Enable only the adapters you use.** The Helm chart pre-populates `ADAPTER_URLS` with
  the full adapter set but ships every adapter subchart **disabled**, so no adapter runs
  until you enable one. Leave it that way for adapters you do not need.
- **Give adapters their own ServiceAccount.** By default an adapter shares the
  `meshery-server` ServiceAccount and therefore the Server's Kubernetes reach. Use
  `serviceAccountNameOverride` with a scoped role so enabling an adapter does not extend
  cluster-admin-equivalent rights to it. See
  [Least-privilege RBAC](#least-privilege-rbac) above.
- **Isolate the adapter channel.** Meshery Server reaches adapters over gRPC without TLS
  today, and that channel carries the kubeconfigs for the selected Kubernetes contexts, so
  treat it as trusted-network-only: co-locate adapters in the Meshery namespace and use
  NetworkPolicy to allow adapter ports only from Meshery Server. The copyable policy, the
  mesh-mTLS option, and the residual risk are in
  [The Server-to-adapter channel](#the-server-to-adapter-channel) above.
- **Control egress.** An extension inherits the network reach of the process it runs in.
  Apply egress policy so a server-side extension can only reach the destinations your
  deployment requires.
- **Keep the container hardening on.** The
  [pod and container security context](#pod-and-container-security-context) above bounds
  what an in-process extension can do to the host, even though it does not bound what the
  extension can do inside Meshery.
- **Review models and integrations you import.** Registry content shapes what Meshery
  designs and deploys. Prefer the maintained
  [integrations catalog]({{< ref "extensions/models/_index.md" >}}) over ad-hoc registration.

### Removing an extension, and responding to a bad one

- **To remove a UI extension** delivered by a Remote Provider, the provider stops offering
  it in the capabilities document; it is no longer loaded on the next session.
- **To remove a server-side extension**, restart Meshery Server after the package is gone
  or the capability withdrawn. A loaded Go plugin does not unload in place.
- **To pin away from a bad version**, set `SKIP_DOWNLOAD_EXTENSIONS=true` and restore the
  package version you trust under `~/.meshery/provider/<provider-name>/<package-version>`,
  or pin capabilities with `PROVIDER_CAPABILITIES_FILEPATH`.
- **Report a suspected vulnerability in a Meshery extension** the same way you would report
  one in the core platform, through the process in
  [Security Vulnerabilities]({{< ref "project/security-vulnerabilities.md" >}}). Extensions
  maintained in the `meshery-extensions` GitHub organization are handled by Meshery
  maintainers; extensions distributed elsewhere are the responsibility of their publisher,
  and Meshery has no mechanism to disable an extension in a deployment it does not operate.

{{% alert title="The core project does not vet third-party extensions" color="warning" %}}
Meshery's maintainers are responsible for the core platform and the extensions published
under the `meshery-extensions` organization. The security of any other extension is the
responsibility of its author and of the operator who enables it. Review a third-party
extension before enabling it, and enable only what your deployment actually needs.
{{% /alert %}}

## Hardening checklist

- [ ] `PROVIDER` pinned to a Remote Provider and `PROVIDER_BASE_URLS` narrowed
      to that provider - not left at the shipped defaults.
- [ ] Pin **verified on the running deployment**, not in a values file:
      `/api/providers` returns one key and it is not `Local`; a
      `?provider=Local` request comes back pinned; the `PROVIDER` env var is
      non-empty on the workload.
- [ ] Any instance that legitimately runs the Local Provider is unreachable
      beyond its operator - `ClusterIP` plus port-forward, or a loopback-only
      Docker publish - since Meshery has no bind-address option.
- [ ] Admission policy or pipeline check rejects a Meshery workload with an
      empty or `Local` `PROVIDER` while an Ingress or `LoadBalancer` targets it.
- [ ] ServiceAccount RBAC scoped to the minimum required; `rbac.nodes` enabled
      only where needed.
- [ ] Per-cluster, least-privilege credentials in multi-cluster/multi-cloud.
- [ ] `podSecurityContext`/`securityContext` set: non-root, no privilege
      escalation, dropped capabilities, read-only root FS (with a writable data
      volume), `RuntimeDefault` seccomp.
- [ ] Operator hardened with equivalent security context.
- [ ] kubeconfig and provider secrets sourced from Kubernetes Secrets / external
      manager, never committed.
- [ ] TLS terminated at ingress; provider egress over verified HTTPS; no
      kubeconfig context using `insecure-skip-tls-verify`.
- [ ] Ingress certificate issued and renewed by your certificate management
      infrastructure (for example cert-manager), not managed by hand.
- [ ] Certificate lifetimes and renewal windows reviewed; expiry alerts in
      place.
- [ ] Adapter channel treated as trusted-network-only: adapters co-located with
      Meshery Server, Services left `ClusterIP` and off any ingress, and
      NetworkPolicy limiting adapter ports to Meshery Server.
- [ ] Only the Kubernetes contexts an operation needs are selected when
      deploying a design - the adapter channel carries a kubeconfig for each.
- [ ] **Operator MeshSync mode only** (embedded is the shipped default and has
      no broker, so skip this and the next item there): Broker reachability
      matched to where Meshery Server runs - for an out-of-cluster Server,
      Broker left `ClusterIP` with the managed port-forward enabled rather than
      exposing `4222/tcp`; for an in-cluster Server managing remote clusters,
      each remote Broker exposed deliberately and locked to the Server's
      origin, since those spokes get no port-forward and a `ClusterIP` remote
      can never be reached.
- [ ] **Operator MeshSync mode only:** Broker token auth confirmed present:
      `kubectl get secret meshery-nats-auth -n meshery` (Operator `v1.0.0`+).
      In embedded mode the Secret is legitimately absent.
- [ ] If the Broker must be exposed: `spec.service.loadBalancerSourceRanges` set
      to the Server's origin, private connectivity preferred, and the
      unauthenticated monitoring port (`8222/tcp`) restricted alongside `4222`.
- [ ] Where a service mesh is available, strict mTLS enabled in the Meshery
      namespace so the adapter and Broker channels are encrypted in transit.
- [ ] Dedicated namespace with network policies, quotas, and restricted Pod
      Security.
- [ ] Images pinned to immutable version tags from a trusted/mirrored registry
      and scanned.
- [ ] Every enabled extension reviewed and attributed to a trusted publisher;
      unused extensions left disabled.
- [ ] Extension packages pinned (`SKIP_DOWNLOAD_EXTENSIONS`, and
      `PROVIDER_CAPABILITIES_FILEPATH` where the extension set should be fixed).
- [ ] Adapters enabled only where needed, given scoped ServiceAccounts
      (`serviceAccountNameOverride`), and reachable only from Meshery Server.
- [ ] Egress policy accounts for any destination an enabled extension requires.

{{< related-discussions tag="meshery" >}}
