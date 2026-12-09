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

Provider selection deserves its own place in a hardening review because it is
the one configuration choice that can switch off Meshery's authentication and
authorization model **wholesale**. Every other control on this page narrows what
an authenticated deployment can do. This one decides whether the deployment is
authenticated at all.

The good news is that the control is decisive: pin `PROVIDER` to a Remote
Provider and the Local Provider is not merely hidden, it is never registered.

### What `PROVIDER` enforces

With `PROVIDER` set to a Remote Provider's registered name, Meshery Server
enforces it at **boot**, not per request:

- **Only that provider is registered.** Every other registration - the Local
  Provider included - is dropped from the provider map before the server starts
  serving. The startup log records it: `PROVIDER is pinned to
  "cloud.meshery.io"; unregistering every other provider (including Local)`.
- **Client hints cannot override it.** The `meshery-provider` cookie, the
  matching header, and `?provider=` are ignored while a provider is pinned, so a
  stale Local cookie from an earlier session cannot switch back.
- **The provider APIs agree.** `/api/providers` and its SSE stream report only
  the pinned provider, and `/api/provider?provider=Local` does not stick - the
  request is logged as ignored and the cookie is set to the pinned provider.
- **A request that somehow resolves to another provider is rejected** with
  `401`.
- **A misconfiguration fails closed.** If `PROVIDER` is set to a value that
  matches no registered provider, Meshery **refuses to start** rather than
  falling back to the chooser, because the chooser would offer the
  unauthenticated Local Provider.

Expect the two spellings to differ. `PROVIDER` accepts the canonical provider
name a remote publishes from `/capabilities` (`Meshery`), but each remote is
registered internally under its URL host, so the resolved key - what the startup
log quotes, what `/api/providers` lists, and what the `meshery-provider` cookie
carries - is `cloud.meshery.io`. Both spellings resolve to that same key, but
**prefer the host form**: registration stamps the host before the
`/capabilities` probe runs, so `PROVIDER=cloud.meshery.io` resolves straight
from the provider map with no network call, while `PROVIDER=Meshery` misses that
lookup at boot and falls through to a live `/capabilities` probe of every
registered remote - which, combined with the fail-closed behaviour above, makes
**server startup depend on the Remote Provider being reachable at that moment**.
The host form enforces exactly the same pin without that boot-time dependency.

Leaving `PROVIDER` unset is the other path, and it is the shipped default in
both the Helm chart (`env.PROVIDER: ""`) and Docker Compose: the chooser is
served, and the Local Provider is on it. Pair the pin with a `PROVIDER_BASE_URLS`
list restricted to the provider you actually intend to allow - the default in
both the chart and Compose registers **seven** remotes.

```bash
helm install meshery meshery/meshery --namespace meshery --create-namespace \
  --set env.PROVIDER=cloud.meshery.io \
  --set env.PROVIDER_BASE_URLS=https://cloud.meshery.io
# This returns before the rollout finishes. Wait for the Deployment to be
# available before running the checks below, or add --wait to the command.
```

Configuration detail, including the OAuth callback and re-pointing an existing
deployment, is in
[Preselecting the provider]({{< ref "installation/production/authentication-and-identity.md#preselecting-the-provider" >}}).

### Verify what is actually enforced

Do not verify this from a values file. A values file records intent; these
checks read what the running process is doing. Each one names what a healthy
deployment emits and what a broken one emits - absence of an error is not
evidence.

**1. Confirm the Local Provider is not registered.** `/api/providers` is
unauthenticated by design - it is what the chooser reads - which makes it a
convenient external check:

```bash
curl -fsS https://meshery.example.com/api/providers | jq 'keys'
# Healthy: ["cloud.meshery.io"] - exactly one key, and it is not "Local".
# Broken:  "Local" present, or more than one key - the pin is not in force.
# Neither: a curl error (exit 22, 6, 7) means the endpoint is unreachable or
#          returned non-2xx - that says nothing about the pin, fix the URL first.
# Proof:   ProvidersHandler keys the response by the registration key and
#          trims it to the enforced provider (server/handlers/provider_handler.go).
```

If `Local` appears in that list, it is selectable, whatever your values file
says.

**2. Confirm a stale cookie cannot switch back.** Ask the server to switch to
Local and watch what it sets instead:

```bash
curl -sS -D - -o /dev/null \
  -H 'meshery-provider: Local' \
  'https://meshery.example.com/api/provider?provider=Local' | grep -i '^set-cookie'
# Healthy: set-cookie: meshery-provider=cloud.meshery.io; Path=/; HttpOnly
#          - the pinned provider, not the one you asked for.
# Broken:  meshery-provider=Local - the switch was honoured.
# Neither: no output at all means no Set-Cookie header came back - the request
#          did not reach the handler; check the URL before reading anything in.
# Proof:   ProviderHandler re-sets the cookie to the pinned key
#          (server/handlers/provider_handler.go), pinned by a regression test
#          in server/handlers/provider_handler_test.go.
```

The cookie must come back as the pinned provider. The server logs the refusal:
`ignoring provider switch to "Local"; PROVIDER is pinned to "cloud.meshery.io"`.

**3. Confirm the pin survived deployment.** An empty result here means the
chooser - and Local - are live:

```bash
kubectl get deploy meshery -n meshery -o \
  jsonpath='{.spec.template.spec.containers[?(@.name=="meshery")].env[?(@.name=="PROVIDER")].value}'
# Healthy: the provider you pinned, e.g. cloud.meshery.io.
# Broken:  empty output - PROVIDER is unset, so the chooser is served.
# Neither: a NotFound error means the Deployment or its container is named
#          something else here; empty output only means "unset" once the
#          jsonpath matched a real container.
# Proof:   the chart ships env.PROVIDER: "" at line 18 of
#          install/kubernetes/helm/meshery/values.yaml.
```

That same check is worth running in CI against your rendered manifests, so a
values change that drops the pin fails the pipeline rather than the audit.

### These are deployment-time controls, not a runtime guard

Be clear-eyed about where the boundary is, because the enforcement above happens
at one moment - process start - and reads one input:

- **Nothing inspects exposure.** Meshery does not check its bind address,
  Service type, or whether an ingress is in front of it when deciding whether to
  serve the Local Provider. There is no bind-address setting at all: the server
  listens on its port on every interface, and confining it is your container or
  Kubernetes networking, not a Meshery option.
- **There is no warning.** A deployment serving the Local Provider on a public
  address raises no banner and logs no warning. Nothing objects.
- **The Local Provider is doing exactly what it was designed to do.** It
  performs no authentication and is single-user by design, so Meshery can run
  with zero external dependencies. That is not the defect. The gap is that
  nothing in the product prevents it being used outside that intent.

So a pinned `PROVIDER` is a real control, and it is the one that makes Local
unreachable - but it only holds where it is actually set. That is a property of
your deployment pipeline, not a guarantee the product enforces for you.

### Make an exposed Local Provider impossible

In descending order of strength:

1. **Pin `PROVIDER` to a Remote Provider, with a single-entry
   `PROVIDER_BASE_URLS`.** This is the only control that removes the Local
   Provider rather than hiding it, and it fails closed on a typo. Everything
   else on this list is a fallback for deployments that legitimately run Local.
2. **Do not expose a deployment that runs Local.** The chart defaults to
   `service.type: LoadBalancer`; a demo or development instance left on the
   chooser should be `ClusterIP` reached by port-forward instead. Under Docker,
   publish to loopback rather than every interface:
   `-p 127.0.0.1:9081:9081`. Because Meshery has no bind-address option, the
   publish mapping and the Service type *are* the bind control.
3. **Restrict who can reach Meshery Server at all** with a NetworkPolicy that
   admits traffic only from your ingress controller, and keep the ingress in
   front so TLS and any edge authentication apply. **You must also admit the
   kubelet's probe traffic, and you must do it by source, not by opening the
   port.** The chart ships `probe.livenessProbe.enabled: true` and
   `probe.readinessProbe.enabled: true`
   (`install/kubernetes/helm/meshery/values.yaml`), and both `httpGet` the
   Server's `http` port - which is containerPort `8080`, the port that serves
   Meshery's entire REST and GraphQL API and the UI
   (`install/kubernetes/helm/meshery/templates/deployment.yaml`). Unlike the
   adapter probes, which ship disabled, those probes run at chart defaults.

   **Whether rule 1 alone denies them is a property of your CNI, not a
   Kubernetes guarantee.** An ingress-controller `podSelector` matches no node,
   so where the CNI applies ingress policy to node-sourced probe traffic the
   Server goes NotReady and then CrashLoops - but not every CNI does. Settle it
   by observation before adding anything, because rule 2 is not free: it is the
   `ipBlock` whose cost the precondition below spells out.

   Start with this policy, which is complete and copyable as it stands. For many
   clusters it is the finished article:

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
       # Rule 1 - the API and UI, restricted to the ingress controller.
       # ADMITS: (8080/tcp, ingress-controller pods in that namespace).
       # REQUIRED: exactly that one pair, plus the kubelet's probes if and only
       #           if your CNI subjects them to ingress policy - which is what
       #           the observation below decides. Nothing else in-cluster dials
       #           Meshery Server: MeshSync publishes to NATS, adapters are
       #           dialled BY the Server, the Operator only watches custom
       #           resources. Adjust the selectors to match your ingress
       #           controller.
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

   Now find out whether your cluster needs more. **Two preconditions before the
   reading means anything**, both of which this page has been caught assuming
   elsewhere: the policy must actually select the Server pod, and your cluster
   must enforce NetworkPolicy at all. Apply the policy above, confirm the pod
   has been **steady-state Running** long enough that its liveness probe is
   already active (the chart sets `probe.livenessProbe.initialDelaySeconds: 80`,
   so a pod younger than ~80s has not started liveness yet and cannot show the
   Broken signature), then:

   ```bash
   kubectl get pods -n meshery -l app.kubernetes.io/name=meshery
   sleep 90
   kubectl get pods -n meshery -l app.kubernetes.io/name=meshery
   # Healthy: the pod is listed in BOTH readings, READY 1/1, STATUS Running,
   #          RESTARTS unchanged between them - the policy selects this pod and
   #          the probes still pass, so your CNI does not apply ingress policy
   #          to them. Rule 2 is pure cost here; stop, and keep the policy above
   #          as your finished article. Read the enforcement caveat below first.
   # Broken:  READY drops to 0/1 (~16s after applying) and RESTARTS climbs
   #          (~48s later) - the probes are being denied and you need rule 2.
   # Neither: "No resources found" in the first reading means this label selects
   #          nothing here, so the policy selects nothing either and the
   #          observation is void - fix the selector before reading on. READY
   #          0/1 with RESTARTS still 0 means the pod was not yet past its
   #          liveness initial delay when you started; wait for it to settle at
   #          1/1 and repeat from the top.
   # Proof:   all four thresholds are the chart's own, in
   #          install/kubernetes/helm/meshery/values.yaml - probe.readinessProbe
   #          periodSeconds 4 x failureThreshold 4 after initialDelaySeconds 10,
   #          and probe.livenessProbe periodSeconds 12 x failureThreshold 4
   #          after initialDelaySeconds 80, both enabled: true.
   ```

   **A Healthy reading proves the probes are not filtered. It does not prove the
   policy restricts anything.** A cluster whose CNI ships no NetworkPolicy
   enforcement at all - kindnet, or plain Flannel with no policy controller -
   produces exactly the same output, because there rule 1 admits nothing and
   denies nothing: the pod is reachable from everywhere and the probes pass for
   the same reason. Before trusting either branch, establish that your cluster
   enforces policy at all, by whatever means your platform documents. Where it
   does not, **every NetworkPolicy on this page is decorative**, and your real
   controls are item 1 (pin `PROVIDER` to a Remote Provider) and item 2 (do not
   expose the deployment).

   If the observation came back Broken: because the probe and the API share one
   port, you cannot separate them by port - separate them by **source**, with an
   `ipBlock` covering your node CIDRs:

   ```yaml
   apiVersion: networking.k8s.io/v1
   kind: NetworkPolicy
   metadata:
     name: meshery-server-ingress-and-probes
     namespace: meshery
   spec:
     podSelector:
       matchLabels:
         app.kubernetes.io/name: meshery
     policyTypes:
       - Ingress
     ingress:
       # Rule 1 - the API and UI, restricted to the ingress controller.
       # ADMITS: (8080/tcp, ingress-controller pods in that namespace).
       # REQUIRED: exactly that one pair. Nothing else in-cluster dials Meshery
       #           Server - MeshSync publishes to NATS, adapters are dialled BY
       #           the Server, and the Operator only watches custom resources.
       #           Adjust the selectors to match your ingress controller.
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
       # Rule 2 - the kubelet's probes, admitted by SOURCE.
       # ADMITS: (8080/tcp, every address in the listed CIDRs) - see the
       #         precondition below, which decides how wide that really is.
       # REQUIRED: the kubelet on each node running a Meshery Server pod.
       #           An empty `from` here would admit every pod in the cluster to
       #           Meshery's whole API and UI, which is the exposure this
       #           section exists to prevent.
       - from:
           - ipBlock:
               # RFC 5737 documentation range - replace with your own node
               # CIDRs, and check them against your pod CIDRs first.
               cidr: 192.0.2.0/24
         ports:
           - protocol: TCP
             port: 8080
   ```

   **Check this precondition before you rely on rule 2 as a boundary.** How much
   that `ipBlock` admits is a property of *your* cluster, not a fact about
   Kubernetes, and it fails toward exposure in two ways:

   - **On every CNI**, a pod with `hostNetwork: true` shares its node's network
     namespace and therefore its source address, so rule 2 admits every
     host-network pod on every node it covers. There is no CIDR that separates
     the kubelet from a host-network pod on the same node.
   - **On CNIs that allocate pod IPs from the node subnets** - the Amazon VPC
     CNI, which is the EKS default, and Azure CNI in node-subnet mode - ordinary
     pod addresses fall *inside* the node CIDRs. There the `ipBlock` admits
     every pod in those subnets, which is the exposure the rule was written to
     prevent.

   So confirm your node CIDRs do not contain pod IPs before treating this as a
   restriction. Compare `kubectl get nodes -o wide` (INTERNAL-IP) against
   `kubectl get pods -A -o wide` (IP) - if they come from the same range, this
   `ipBlock` is not a boundary. Where the ranges overlap, the clean answer is a
   CNI-native host entity selector that means "the node itself" rather than an
   address range - Cilium's `fromEntities: host`, for example.

   **If you widen the rule instead, be clear about what does and does not
   compensate.** Nothing at the ingress does: rule 2 admits traffic to the
   Server's **pod IP**, which by construction never traverses the ingress, so
   ingress authentication is inert against exactly the sources the widening lets
   in. What compensates is item 1 - a `PROVIDER` pinned to a Remote Provider
   puts the **data-carrying** surface of `8080` behind a provider session:
   designs, connections, credentials and kubeconfigs all sit behind
   `AuthMiddleware`, so a wider admitted set reaches an authenticating endpoint
   for anything that matters. Be precise about the remainder, though: a few
   routes on that same port are unauthenticated by design and stay reachable -
   `/api/provider`, `/api/providers` and `/api/providers/stream`, which the
   chooser reads (and which [check 1](#verify-what-is-actually-enforced) uses
   for exactly that reason), plus `/healthz/live` and `/healthz/ready`, which
   the probes must reach without credentials. All five are registered with a
   plain `HandleFunc` and no `AuthMiddleware` in `server/router/server.go`.
   Item 4 helps only because it forces that same pin. **On a Local Provider
   deployment a widened rule 2 is uncompensated**: the Local Provider performs
   no authentication at all, so every source the `ipBlock` admits reaches the
   whole Meshery API unauthenticated. The answer there is item 1 or item 2 -
   pin the provider, or do not expose the deployment - not this rule.

   See
   [Networking & Connectivity]({{< ref "installation/production/networking-and-connectivity.md" >}}).
4. **Enforce the rule in your platform, since Meshery will not.** An admission
   policy (Kyverno, Gatekeeper) or a pipeline check that **rejects any Meshery
   workload whose `PROVIDER` environment variable is empty or `Local` while an
   Ingress or `LoadBalancer` Service targets it** is what turns "we always pin
   the provider" from a convention into a control. This is the interlock the
   product does not have; you can supply it at the layer that does.

{{% alert title="Local Provider plus exposure is the one combination to forbid outright" color="warning" %}}
A deployment running the Local Provider behind an ingress has no authentication
and no authorization - not weakened, absent - and every cluster credential
Meshery holds is available to whoever reaches the URL. Treat "is `PROVIDER`
pinned to a Remote Provider?" as a release gate for any Meshery instance that is
reachable by more than one person, and verify it with the checks above rather
than by inspecting configuration.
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

Every channel Meshery opens across a boundary you do not control is TLS
protected. Two channels that are cluster-internal by default - the Broker and
the Server-to-adapter gRPC path - are not encrypted today, and both have real
mitigations you can apply now. "Cluster-internal by default" is the load-bearing
part: the Broker stops being internal the moment you deliberately expose it
(see [Securing the Broker channel](#securing-the-broker-channel)), and nothing
encrypts it once you do. Know which channel is which before you draw your
network boundary.

| Channel | Encrypted in transit | Authenticated | Where it is covered |
| :--- | :--- | :--- | :--- |
| Browser / `mesheryctl` → Meshery Server | Yes - TLS you terminate at the ingress | Yes - provider session | [Below](#channels-you-already-terminate-and-verify) |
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

[Meshery Adapters]({{< ref "concepts/architecture/adapters.md" >}}) are optional, and the
default posture is already narrow: the Helm chart ships every adapter subchart
**disabled**, and each adapter's Service is `ClusterIP` with its `ingress` block
off, so nothing outside the cluster can reach an adapter port. If you run no
adapters, this channel does not exist in your deployment.

Where you do run adapters, be precise about what the channel is:

- **It is plaintext, and that is not configurable.** Meshery Server dials each
  adapter with gRPC insecure transport credentials. There is no TLS option, no
  mutual TLS, and no verification of the adapter's identity - the Server will
  talk to whatever answers on the address in `ADAPTER_URLS`.
- **It carries cluster credentials, not just operation declarations.** When
  Meshery dispatches a design component to an adapter, the request includes the
  **full kubeconfig generated for each selected Kubernetes context**, credential
  and all. The same is true of the adapter operations invoked from the UI. And
  the request carries the kubeconfigs for *every* context selected for the
  operation, not only the one the adapter is acting on.

That second point is what raises the stakes. Anything able to observe this
channel, or to impersonate an adapter on it, obtains working credentials to the
clusters Meshery manages.

There is no transport-security option to enable in Meshery today, and no
tracking issue yet for adapter mTLS. What follows is what actually reduces the
exposure, in order of effect:

1. **Do not enable adapters you do not use.** The chart pre-populates
   `ADAPTER_URLS` with the full adapter set, but every adapter subchart is
   disabled, so no adapter runs until you enable one. Leave the ones you do not
   need disabled - the cheapest mitigation is an absent channel.
2. **Keep adapters co-located with Meshery Server**, in the same namespace and
   the same cluster. Never point `ADAPTER_URLS` at an address that leaves the
   cluster or host network, never front an adapter with an ingress, and leave
   each adapter Service at `ClusterIP`.
3. **Restrict adapter ports to Meshery Server with NetworkPolicy.** Adapter pods
   carry the adapter's chart name in `app.kubernetes.io/name`; Meshery Server's
   pods carry `app.kubernetes.io/name: meshery`.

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
           values:
             - meshery-istio        # 10000
             - meshery-linkerd      # 10001
             - meshery-consul       # 10002
             - meshery-nsm          # 10004
             - meshery-app-mesh     # 10005
             - meshery-traefik-mesh # 10006
             - meshery-kuma         # 10007
             - meshery-nginx-sm     # 10010
             - meshery-cilium       # 10012
     policyTypes:
       - Ingress
     ingress:
       # Rule 1 - the adapter gRPC ports, restricted to Meshery Server.
       # ADMITS: (10000-10012/tcp, Meshery Server pods in this namespace).
       # REQUIRED at chart defaults: exactly that one pair. Meshery Server is
       # the only caller of an adapter port - nothing else dials an adapter,
       # and the kubelet does not probe one, because every adapter chart ships
       # probe.livenessProbe.enabled: false and probe.readinessProbe.enabled:
       # false. If you ENABLE either probe, it httpGets the adapter's OWN http
       # port (10000+) from the kubelet on the node, which no podSelector can
       # match - and whether THAT is denied depends on your CNI, exactly as it
       # does for Meshery Server's own probes. Observe before you widen: enable
       # the probe, wait, and see whether the adapter goes NotReady. Only if it
       # does, admit it by SOURCE - a second rule with
       # `from: [ipBlock: {cidr: <your node CIDRs>}]` on those same ports.
       # NOT an empty `from`: these are the adapter's operational gRPC ports,
       # the ports rule 1 exists to restrict and the channel that carries full
       # kubeconfigs in plaintext, so an empty `from` would not add a probe
       # exception - it would cancel rule 1 and open that channel to every pod
       # in the cluster.
       # A node-CIDR ipBlock is narrower than that, but it is NOT the kubelet
       # alone: it admits every hostNetwork: true pod on those nodes, and on a
       # node-subnet CNI (Amazon VPC CNI, Azure CNI in node-subnet mode) it
       # admits ordinary pods too. On this channel that is a real widening -
       # read the precondition under the Meshery Server policy before relying
       # on it, and prefer leaving the probes disabled.
       - from:
           - podSelector:
               matchLabels:
                 app.kubernetes.io/name: meshery
         ports:
           - protocol: TCP
             port: 10000
             endPort: 10012
   ```

   `endPort` needs a CNI that supports NetworkPolicy port ranges; if yours does
   not, list the adapter ports you actually run individually. If Meshery Server
   runs **out-of-cluster**, the pod selector under `from` will not match it -
   replace it with an `ipBlock` for the Server's source address.

   The kubelet caveat in the comment is latent rather than immediate: at chart
   defaults the adapter has no probes, so this policy is complete as written.
   Turning `probe.livenessProbe.enabled` or `probe.readinessProbe.enabled` on
   **after** applying it is what breaks the pod, because selecting these pods
   isolates them for ingress and a probe arriving from the node matches no
   `from` source. Admit the probe by node CIDR when you do, never by widening
   `from`: the port under discussion is the adapter's operational gRPC port,
   which carries kubeconfigs in plaintext, so the source restriction is the
   entire protection this policy provides.

   Be clear about what that node-CIDR rule costs you here, because this is the
   channel where it costs the most. It admits every `hostNetwork: true` pod on
   the covered nodes - host-network pods carry the node's own address on every
   CNI - and on a node-subnet CNI (Amazon VPC CNI, Azure CNI in node-subnet
   mode) it admits ordinary pods in those subnets as well. The alert at the end
   of this section names a host-network pod as an adversary that can read a
   kubeconfig off this channel; a node-CIDR rule admits exactly that adversary
   to the port, so the two statements agree rather than conflict. Check the
   precondition under
   [the Meshery Server policy](#make-an-exposed-local-provider-impossible)
   before adding this rule, and prefer the alternative the defaults already give
   you: leave the adapter probes disabled and you never need the rule at all.

   Verify the selector *before* you verify connectivity. A `podSelector` that
   matches no pods is inert, and an inert policy looks exactly like a working
   one: the adapter still responds, so a connectivity check alone tells you
   nothing. Confirm each value you listed actually selects its adapter pod:

   ```bash
   kubectl get pods -n meshery -l app.kubernetes.io/name=meshery-istio
   # Healthy: the adapter pod is listed - the selector matches something.
   # Broken:  "No resources found" (on stderr) - that value restricts nothing
   #          and the rule is inert.
   # Neither: repeat per adapter you listed; a match for one value says nothing
   #          about the others, and adapters you do not run are expected to miss.
   # Proof:   each adapter chart's <chart>.selectorLabels template emits
   #          app.kubernetes.io/name: <chart name> - line 50 of
   #          charts/meshery-istio/templates/_helpers.tpl, and the same
   #          define in each sibling adapter chart.
   ```

   These label values hold for the adapter charts vendored in this repository.
   Adapters deployed by other means may carry different labels - read the pod's
   own labels (`kubectl get pod <adapter> -n meshery --show-labels`) and match
   on those instead. Once the selector is confirmed, verify the adapter still
   responds - a design deploy that reaches it succeeds, and the connection's
   adapter status stays live - before you consider the policy done.
4. **Encrypt the channel with a mesh you already run.** Meshery does not
   originate TLS on this connection, but a service mesh sidecar will wrap it. If
   the Meshery namespace is part of a mesh, enabling strict mTLS there
   (for example Istio's `PeerAuthentication` in `STRICT` mode) gives the adapter
   channel transport encryption *and* peer authentication today, with no change
   to Meshery.
5. **Shrink what the channel carries.** Because the request carries every
   selected context's kubeconfig, deploying with only the contexts you need
   selected puts fewer credentials on the wire. Pair that with least-privilege,
   short-lived per-cluster credentials as described in
   [Secrets and kubeconfig handling](#secrets-and-kubeconfig-handling) and
   [Least-privilege RBAC](#least-privilege-rbac), so a credential that is
   observed is worth less and expires sooner.

{{% alert title="A NetworkPolicy is not encryption" color="warning" %}}
Steps 1 to 3 control **who may open a connection**. They do not protect the
bytes once it is open. Anything on the packet path - a compromised node, a
host-network pod, an unencrypted CNI overlay, or anyone who can take a packet
capture in the cluster - can still read a kubeconfig off this channel. Note that
a host-network pod appears in that list *and* is admitted by any node-CIDR
`ipBlock` you add for the adapter probes, since it carries the node's own
address: the probe rule does not merely fail to exclude that adversary, it opens
the port to it. That is one more reason to leave the adapter probes disabled, as
they ship. Only step 4, a mesh mTLS overlay, closes that gap today. Until Meshery supports mTLS on
the adapter channel natively, treat every node that can see pod-to-pod traffic
in the Meshery namespace as a node that can see your cluster credentials, and
scope those credentials accordingly.
{{% /alert %}}

<a id="broker-exposure-risk"></a>

## Securing the Broker channel

### Broker authentication is already on, by default

**You do not have to configure broker authentication, and there is no
"unauthenticated broker" mode to disable.** With
[MeshSync in operator mode]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#meshsync-deployment-modes" >}}),
the Meshery Operator's broker reconciler creates the `meshery-nats-auth` Secret
with a freshly generated token **before** the NATS StatefulSet starts, on every
reconcile. It is a no-op once the Secret exists, so the token stays stable
rather than rotating and dropping client connections. NATS itself is rendered
with `authorization { token: … }`, sourced from that Secret by `secretKeyRef`.

Both clients get the token the same way, and never over the network:

- **MeshSync.** The Operator's MeshSync reconciler republishes the token into
  MeshSync's namespace - mirroring the Secret when the broker runs in a
  different namespace - and delivers it by `secretKeyRef`. The token is
  deliberately kept out of the `MeshSync` custom resource's status, which is
  broadly readable.
- **Meshery Server.** It reads the token from the Secret and refuses to connect
  without it: an empty token is treated as "the Operator has not finished
  provisioning yet", and the next connect cycle retries. Tokenless brokers are
  not supported.

Two things follow for an operator. First, the default MeshSync mode is
**embedded**, which runs discovery in-process with no NATS broker at all - in
that mode this channel does not exist. Second, in operator mode you can confirm
the control is present in one command:

```bash
kubectl get secret meshery-nats-auth -n meshery
# Run this only in operator MeshSync mode - see the caveat below.
# Healthy: the Secret is listed, TYPE Opaque, DATA 1.
# Broken:  NotFound in operator mode - the Operator has not provisioned a token.
# Neither: NotFound in embedded mode (the shipped default) is correct, not a
#          finding - there is no NATS broker to authenticate to.
# Proof:   BrokerReconciler.ensureAuthSecret creates it unconditionally on
#          every reconcile (meshery-operator controllers/broker_controller.go).
```

Token provisioning arrived in Meshery Operator `v1.0.0`. If that Secret is
missing on a long-lived deployment, you are on an older Operator - upgrade it
rather than working around it. See
[How Meshery Server manages Meshery Operator]({{< ref "installation/upgrades/index.md#how-meshery-server-manages-meshery-operator" >}}).

### The broker is not exposed by default, and usually never needs to be

The Helm chart does not deploy the broker. `charts/meshery-broker` renders a
single `Broker` custom resource - its entire spec is `version`, `service` and
`size` - and the Meshery Operator reconciles that into the NATS StatefulSet and
Services. With `spec.service.type` unset, the broker stays `ClusterIP`, so
`4222/tcp` is not reachable from outside the cluster.

An out-of-cluster Meshery Server does **not** require you to change that. It
automatically establishes a self-healing port-forward to the NATS pod through
the Kubernetes API server, binds it to `127.0.0.1`, and connects NATS over it.
The broker session therefore travels inside the API server's authenticated TLS
connection rather than across your network in the clear. It is on by default
out-of-cluster, skipped in-cluster, and disabled with
`MESHERY_MANAGED_BROKER_PORTFORWARD=false`. The kubeconfig credential Meshery
uses needs `create` on `pods/portforward` in the broker's namespace. See
[Managed port-forward]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#managed-port-forward-automatic" >}}).

**Leaving the broker cluster-internal is the strongest broker hardening
available today.** It is also the default.

### What is missing: transport encryption

There is no TLS anywhere in the broker path - not in the `Broker` custom
resource definition, not in the Operator's reconciler, and not in the NATS
manifests it applies. The token authenticates the client, but the token itself
and all MeshSync payloads (your clusters' resource inventory) cross the wire in
plaintext.

This is not a Helm flag anyone forgot to set. Because the chart only renders a
`Broker` custom resource, enabling TLS requires a `BrokerSpec` API change in
meshery-operator, reconciler work to issue, mount and rotate certificates,
client-side trust in Meshery Server and MeshSync, and only then a chart value.
It is tracked in
[meshery/meshery#21444](https://github.com/meshery/meshery/issues/21444), with
the explicit requirement that a default install must not get harder.

### Constrain the path in the meantime

Restrict the broker's **client port** to its only two legitimate clients,
whether or not the broker is exposed externally. NATS pods carry the upstream
chart's labels; the Operator labels MeshSync with `app: meshery` and
`component: meshsync`.

The policy below restricts `4222/tcp` to those two clients and admits
`8222/tcp` from **any** source through an explicit second rule. That second rule
is required, and it has **three distinct sources across four call sites** - the
kubelet and the MeshSync pod, both hard requirements, plus Meshery Server
itself, a soft one. They are enumerated in the manifest comment and again below
it.

Selecting a pod in a policy with `policyTypes: [Ingress]` isolates it for
ingress, so a port left out of every rule is **denied**, not left open. Omitting
`8222` does not leave it unrestricted - it blocks the probes.

{{% alert title="How this required set was derived, and why that matters" color="info" %}}
The `8222` caller list was built by tracing **callers across repositories** -
`meshery/meshery`, `meshery/meshkit`, `meshery/meshsync` and
`meshery/meshery-operator` - including callers that resolve the endpoint by port
**name** (`monitor`) rather than by number. Grepping for the literal `8222` in
this repository alone cannot produce a correct answer: Meshery Server's own two
call sites reach the port through meshkit's `GetEndpointForPort("monitor")`, so
no port-number search under `server/` finds them. Apply the same method before
trusting any port claim on this page.
{{% /alert %}}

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
    # Rule 1 - the client port, restricted to the two legitimate clients.
    # ADMITS: (4222/tcp, Meshery Server pods) and (4222/tcp, MeshSync pods),
    #         both in this namespace only.
    # REQUIRED: exactly those two - Meshery Server connects as "meshery-server"
    #           and MeshSync as "meshsync". Nothing else is a NATS client.
    # NOT MATCHED by either selector, and NOT NEEDED: an out-of-cluster Meshery
    #           Server using the managed port-forward. That connection is
    #           originated inside this pod's own network namespace by the
    #           kubelet, so no ingress rule applies to it. Do not add a
    #           node-CIDR ipBlock for it - see below this manifest.
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: meshery   # Meshery Server, in-cluster
        - podSelector:
            matchLabels:
              app: meshery
              component: meshsync               # MeshSync, labelled by the Operator
      ports:
        - protocol: TCP
          port: 4222
    # Rule 2 - the monitoring port, admitted from ANY source (empty `from`).
    # ADMITS: (8222/tcp, every source).
    # REQUIRED: THREE distinct sources across FOUR call sites -
    #   1. HARD - the kubelet on the node. All three NATS probes (startupProbe,
    #      readinessProbe, livenessProbe) httpGet the `monitor` port, and no
    #      podSelector can ever match a node. Deny it and the pod CrashLoops.
    #   2. HARD - MeshSync's own pod, in operator mode. MeshSync GETs
    #      http://<broker>:8222/connz and refuses to start if it never
    #      succeeds - before the NATS client is created.
    #   3. SOFT - MESHERY SERVER ITSELF, at two call sites, both reaching this
    #      port through meshkit by port NAME rather than number: the broker
    #      status check and the MeshSync status check, both HTTP GETs to
    #      /connz, issued on every status poll rather than once at startup.
    #      Denying it does not break status reporting - the live data
    #      connection on 4222 promotes both controllers to Connected anyway -
    #      it silently removes one of the two inputs that status rests on.
    # Because selecting these pods isolates them for ingress, a port left out
    # of every rule is denied - deleting this rule does not leave 8222 open, it
    # blocks the probes, fails startup, CrashLoops the NATS StatefulSet and
    # takes MeshSync down on every managed cluster.
    # If you narrow this rule at all, the admitted set must still cover BOTH
    # hard sources - the node CIDRs (kubelet) and the pod CIDR or a MeshSync
    # podSelector (MeshSync) - and should still cover Meshery Server (its
    # podSelector in-cluster, or its egress address out-of-cluster). Never
    # narrow it to the rule 1 client selectors.
    - ports:
        - protocol: TCP
          port: 8222
```

`8222` is admitted from any source because it has **three sources across four
call sites** that no single selector can express, not because the port is
harmless. Two of them are **hard requirements** - deny either and something
breaks outright. The kubelet runs all three NATS probes against it, and
operator-mode MeshSync GETs `/connz` on it as a pre-connection check before it
ever opens a NATS client, erroring out if it never succeeds.

The third, **Meshery Server, is a soft requirement**, and the distinction
matters if you are deciding what to admit. The Server does reach `8222`, on both
its broker-status and its MeshSync-status paths, through meshkit's port-name
lookup - which is why an earlier version of this page saying it "never touches
`8222`" was wrong, and why a reader narrowing rule 2 still has to account for
it. But denying it there does not break status reporting in the normal case,
because Meshery carries a second, authoritative signal that never touches
`8222`: the live MeshSync data connection over `4222`. When Meshery holds that
connection it promotes a present broker and MeshSync to `Connected` regardless
of what the monitoring probe returned. Meshery's own code says why that path
exists, of meshkit's status:

> ...re-probes the broker's monitoring endpoint from Meshery and false-negatives
> when that endpoint isn't reachable even though the data path is up (Docker
> Desktop, cluster-internal broker, etc.)
>
> - `mesheryHoldsLiveBrokerConnection`, `server/handlers/controllers_status_handler.go`

So what denying the Server on `8222` actually costs you is not the status - it
is knowing which signal your status came from. The monitoring probe silently
stops contributing and you are running on the data-path promotion alone, with no
indication that one of the two inputs went dark. That is a poor trade for a port
whose other two callers you have to admit anyway.

**This narrowing advice has been wrong three times, each time for a different
missing caller** - first the kubelet probes, then the MeshSync pod's
pre-connection test, then Meshery Server's own status probes through meshkit.
Weigh that history before you trust a fourth version of it: an empty `from` on
rule 2 is the only form that has never been wrong.

**Narrowing rule 2 to node CIDRs can break MeshSync, and whether it does is a
property of your cluster.** MeshSync is a pod, and there is no SNAT for
in-cluster pod-to-pod traffic, so its packets carry a pod address. Whether a
node-CIDR `ipBlock` excludes that address depends on your CNI: where pod and
node ranges are disjoint it does, and MeshSync is denied; on a node-subnet CNI
(Amazon VPC CNI, Azure CNI in node-subnet mode) pod addresses come from the node
subnets, so the same `ipBlock` admits MeshSync - and every other pod in those
subnets with it. Neither outcome is one to guess at. Either way this is a latent
trap: the running MeshSync keeps working and only fails at its next restart,
long after the policy was applied. If you tighten rule 2 at all, confirm which
case you are in (compare node INTERNAL-IPs against pod IPs, as under
[the Meshery Server policy](#make-an-exposed-local-provider-impossible)), and
make the admitted set cover the pod CIDR as well as the node CIDRs, plus either
an in-cluster Meshery Server `podSelector` or its out-of-cluster egress address.
For a cluster-internal broker, leaving rule 2 with an empty `from` is the
recommended default - `8222` is monitoring-only, so admitting every source
there costs far less than getting this wrong.

Both `from` sources in rule 1 are bare `podSelector`s, which match only pods in
the policy's own namespace. If the Operator placed MeshSync in a different
namespace from the broker - a supported topology, and the reason it mirrors the
auth Secret across namespaces - pair the MeshSync `podSelector` with a
`namespaceSelector` for that namespace, or rule 1 will not match it and its
client connection is denied.

**An out-of-cluster Meshery Server needs no extra rule, and this policy does not
disturb it.** The guide's own recommended default topology - out-of-cluster
Server, `ClusterIP` broker, managed port-forward - is unaffected, and the reason
is worth stating precisely, because the intuitive guess is wrong. Meshery's
managed forward opens a SPDY stream against the pod's `portforward`
**subresource** on the API server (meshkit `utils/kubernetes/portforward.go`,
`(*PortForwarder).forwardOnce` - `Resource("pods").SubResource("portforward")`
builds the request, `spdy.NewDialer` dials it), which is the identical path
`kubectl port-forward` uses. The API server hands that stream to the kubelet, whose CRI
`PortForward` implementation enters the **target pod's own network namespace**
and dials loopback there. The connection is therefore originated inside the NATS
pod as `127.0.0.1`; it never crosses the pod boundary a NetworkPolicy filters,
so no ingress rule applies to it and none is needed. This holds for a `4222`
data connection and for a `kubectl port-forward` you run by hand - including the
`/connz` check below, which is why that check keeps working under this policy.

Do not add a node-CIDR `ipBlock` for `4222`. It would widen the policy to admit
every node-sourced address on the client port while fixing nothing, since a
`127.0.0.1` source matches no `ipBlock` in the first place.

**Do not generalise that into "node-CIDR rules are wrong".** Two things the
kubelet does look identical from the outside and are opposite, and which one you
are facing decides whether an `ipBlock` is the right tool or a pointless
widening:

- **A kubelet probe** is originated by the kubelet on the node and delivered to
  the pod across the pod boundary. NetworkPolicy applies to it, no `podSelector`
  can match a node, and a node-CIDR `ipBlock` is therefore the tool that can
  admit it - which is what the Meshery Server and adapter policies on this page
  use. How *narrow* that rule is depends on your cluster, not on Kubernetes:
  it always admits host-network pods, and on a node-subnet CNI it admits
  ordinary pods too. Check the precondition under
  [the Meshery Server policy](#make-an-exposed-local-provider-impossible).
- **A port-forward** is relayed by the kubelet *into the target pod's own
  network namespace* and arrives as loopback. No NetworkPolicy rule applies to
  it at all, so admitting a source cannot help and only widens the policy.

The question to ask of any traffic before writing a rule for it is not what
component sends it, but **whether it crosses the pod boundary**. Probes do;
forwarded streams do not. And once you know a rule is needed, the second
question is what an address range actually selects in *your* cluster, because
that is a deployment property rather than a fact you can carry between clusters.

Wherever the broker Service *is* exposed externally, the unauthenticated
`/varz` and `/connz` endpoints must still be covered by your source ranges and
firewall rules alongside `4222`; see
[exposing the broker deliberately](#exposing-the-broker-deliberately) further
down in this section.

Verify both halves after applying, in this order:

```bash
# 1. The probes still pass - this is what a wrong policy breaks first.
#    Wait first: applying a policy does not restart the pod, so a denied probe
#    takes ~30s to show as NotReady and ~90s to restart the container. Checking
#    immediately reports 2/2 on a broker the policy has already broken.
#    The label filter below is the policy's FULL podSelector, both labels, so
#    listing the pod also proves the selector matches something. A policy that
#    selects nothing is inert, and an inert policy produces the identical
#    READY 2/2 a working one does.
sleep 120
kubectl get pods -n meshery \
  -l app.kubernetes.io/name=nats,app.kubernetes.io/instance=meshery-nats
# Healthy: the pod is listed, READY 2/2 (the nats container plus the
#          config-reloader sidecar), STATUS Running, RESTARTS not climbing -
#          the selector matches and the probes still pass.
# Broken:  READY drops to 1/2, or RESTARTS climbs - the probes are being denied.
# Neither: "No resources found" means either the broker is not deployed here
#          (embedded MeshSync mode) or your NATS pod does not carry both
#          labels. Either way the policy selects nothing and restricts nothing;
#          check `kubectl get pod <nats-pod> -n meshery --show-labels` before
#          reading anything into the other checks.
# Proof:   meshery-operator pkg/broker/manifests/nats.gen.yaml - the
#          StatefulSet pod template carries both app.kubernetes.io/name: nats
#          and app.kubernetes.io/instance: meshery-nats, and declares two
#          containers with readinessProbe 3x10s and livenessProbe 3x30s, both
#          httpGet the monitor port.

# 2. Both clients are actually connected. Read the broker's own connection
#    list, which names each live client. The wait has a stated exit condition:
#    it ends on the first successful GET, when the port-forward process itself
#    exits, or after ~90s - never later - and the forward is killed on every
#    one of those paths. --max-time is what makes that ceiling real: without
#    it, a broker that accepts the TCP connection but never answers blocks a
#    single iteration forever. meshkit bounds its own /connz probe the same
#    way (connectivityTestTimeout, meshkit models/controllers/helpers.go).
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
# Neither: any curl error and no names says nothing about the policy. Two
#          shapes, distinguished by how long the run took:
#          - fast (seconds), "Connection refused" - the forward never came up.
#            Causes: the broker is not deployed here (embedded MeshSync mode -
#            expected, and the same "Neither" as check 1); the broker is in
#            another namespace (pass its -n); or local port 8222 is already
#            bound (forward to a different local port, e.g. 18222:8222, and
#            curl that). kubectl prints the reason on stderr - read it first.
#          - slow (~95s), "curl: (28) Operation timed out" - the forward came
#            up but the monitoring endpoint never answered. That is the broker
#            being unhealthy, not the policy denying anything; go back to
#            check 1 and read the pod's probe state.
# Proof:   the names are set as the NATS connection name - "meshery-server" in
#          server/models/meshery_controllers.go, "meshsync" in meshsync
#          pkg/lib/meshsync/meshsync.go; meshkit puts them on the wire.
```

Read a connection that is present, never the absence of an error line: meshkit's
NATS handler logs only on disconnect, reconnect, close and discovered-servers,
so a healthy client emits no steady-state message to grep for.

That `/connz` list is the live-connection signal for an out-of-cluster Server
too: `meshery-server` present in it means the managed port-forward is carrying a
live NATS session under this policy, which it does because that forwarded
connection is not subject to ingress rules at all. In the UI, the equivalent
positive signal is the
connection's **Broker status reaching `Connected`** - which Meshery reports only
when it holds a live NATS session or when the same `/connz` probe finds the
named connection. Do **not** read the `broker_networking`
[diagnostic]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#diagnostics" >}})
as evidence of liveness: it is informational, describes only which transport is
in use, and a broker that is present with a dead NATS session emits it
identically to a healthy one.

<a id="exposing-the-broker-deliberately"></a>

If your topology genuinely requires a directly reachable broker - you disabled
the managed port-forward, or a gateway fronts the cluster - expose it
deliberately, on the `Broker` custom resource:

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

- `loadBalancerSourceRanges` and `loadBalancerClass` are `LoadBalancer`-only;
  the custom resource definition rejects them on other Service types. Every
  `spec.service` field is reconcilable in place - the Operator updates the live
  Service, re-derives `status.endpoint`, and reconnects MeshSync without
  recreating pods.
- **Prefer private connectivity** - VPC peering, private link, an internal load
  balancer, or a VPN - over a public address with an allow-list. Use
  `spec.service.externalEndpointOverride` to pin the advertised `host:port` when
  a gateway or NAT sits in front.
- **The monitoring port travels with the client Service.** `meshery-nats`
  publishes both `4222/tcp` and `8222/tcp`, and the NATS monitoring endpoints
  (`/varz`, `/connz`) are not authenticated. Exposing the Service exposes them
  too - cover both ports in your source ranges and firewall rules, and never put
  the broker behind a public ingress.

For the full set of `Broker` knobs, see
[Configuring Meshery Operator, MeshSync, and Broker]({{< ref "guides/infrastructure-management/configuring-operator-meshsync-broker.md" >}}).

{{% alert title="What source ranges do not do" color="warning" %}}
Source ranges, security groups and NetworkPolicy decide **who may connect**.
They do not encrypt anything. Until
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
