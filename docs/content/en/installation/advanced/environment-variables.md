---
title: Server Environment Variables
description: Installation and runtime configuration reference for the environment variables consumed by Meshery Server.
aliases:
- /reference/environment-variables
- /reference/meshery-server-environment-variables
---

Meshery Server loads its configuration from `server/cmd/server-config.env` and from process environment variables, which it reads through Viper (`viper.AutomaticEnv()`).

This page documents:

- Environment variables that operators set for local, Docker, and Kubernetes deployments.
- Runtime variables that Meshery reads from the platform when they are present.

It leaves out test-only variables, such as `RUN_INTEGRATION_TESTS` and `PATH_TO_SQL_FILE`, and internal keys that Meshery sets for itself during startup.

## Core server configuration

| Variable | Default | Description | Example |
| --- | --- | --- | --- |
| `PORT` | `8080` | HTTP listen port for Meshery Server. Local development targets commonly override this to `9081`. | `PORT=9081 make server` |
| `LOG_LEVEL` | `4` | Numeric log level loaded from `server-config.env`. | `LOG_LEVEL=5 make server` |
| `DEBUG` | `false` | Enables debug behavior and forces debug-level logging even when `LOG_LEVEL` is lower. | `DEBUG=true make server-local` |
| `ADAPTER_URLS` | unset | Space- or comma-separated list of Meshery Adapter endpoints to pre-register at startup. Use `host:port` for running adapters. Meshery treats bare decimal ports such as `010000` and `10000` as the same entry. When Meshery successfully deploys a named Docker adapter on that port using its container alias, the alias and port replace the bare entry. | `ADAPTER_URLS='localhost:10000 localhost:10001' make server-local` |
| `USER_DATA_FOLDER` | `$HOME/.meshery/config` | Directory used for Meshery Server state, including the SQLite database. | `USER_DATA_FOLDER=$HOME/.meshery-dev/config make server` |
| `KUBECONFIG_FOLDER` | `$HOME/.kube` | Directory from which Meshery reads Kubernetes configuration files. | `KUBECONFIG_FOLDER=/home/appuser/.kube docker compose up meshery` |
| `KEYS_PATH` | unset (the Meshery Server image sets `/app/server/permissions/keys.csv`) | Path to a CSV file of permission keys that Meshery seeds into its keys store at startup and after a database reset. | `KEYS_PATH=/home/appuser/.meshery/keys.csv make server` |
| `OTEL_CONFIG` | unset | Inline YAML configuration for OpenTelemetry tracing. When unset, tracing is disabled. | `OTEL_CONFIG=$'service_name: meshery-server\nservice_version: 1.0.0\nendpoint: localhost:4317\ninsecure: true' make server-local` |
| `METRICS_PORT` | unset (disabled) | Dedicated HTTP listen port exposing opt-in Prometheus `/metrics` and `/healthz` for Meshery Server telemetry. When unset, the metrics server is disabled. | `METRICS_PORT=9090 make server-local` |

`LOG_LEVEL` values are `0=panic`, `1=fatal`, `2=error`, `3=warn`, `4=info`, `5=debug`, and `6=trace`.

## Provider and authentication configuration

| Variable | Default | Description | Example |
| --- | --- | --- | --- |
| `PROVIDER` | unset | Hard-enforces a single provider at server boot. When set to a remote name, Local is not registered and cannot be selected. If the value does not resolve, the server refuses to start. Accepts `Local` (legacy alias `None`), a registered remote name such as `Meshery`, or a base URL listed in `PROVIDER_BASE_URLS`. A URL resolves without contacting the provider. A name the provider publishes, such as `Meshery`, resolves only if its capabilities load at startup, from the provider or from `PROVIDER_CAPABILITIES_FILEPATH` when that is set, and only if no other remote that answers at startup publishes the same name; otherwise the server refuses to start. A listed remote that does not answer at startup is left out of that match, so set a base URL to tie sign-in to one remote. | `PROVIDER=Meshery` |
| `PROVIDER_BASE_URLS` | Canonical remote-provider list from `install/providers.env` | Comma-separated list of remote provider base URLs that Meshery registers at startup. | `PROVIDER_BASE_URLS=https://cloud.meshery.io` |
| `MESHERY_SERVER_CALLBACK_URL` | `http://<request-host>/api/user/token` | Overrides the OAuth callback URL used when Meshery is behind an ingress, reverse proxy, or load balancer. Its host is also the origin an absolute post-login [deep-link `ref`]({{< ref "reference/extensibility/providers/index.md#deep-link-preservation" >}}) must match. | `MESHERY_SERVER_CALLBACK_URL=https://playground.meshery.io/api/user/token` |
| `PROVIDER_CAPABILITIES_FILEPATH` | unset | Loads provider capabilities from a local JSON file instead of from the remote provider's `/capabilities` endpoint. Every remote in `PROVIDER_BASE_URLS` loads the same file and publishes its `providerName`, so to pin one by that name, list only its URL. Useful for offline development and deterministic testing. | `PROVIDER_CAPABILITIES_FILEPATH=/path/to/capabilities.json` |
| `SKIP_DOWNLOAD_EXTENSIONS` | `false` | Skips downloading or refreshing remote provider extension packages. Existing local packages can still be used. | `SKIP_DOWNLOAD_EXTENSIONS=true make server` |
| `PLAYGROUND` | `false` | Enables playground-specific behavior, including provider preselection flows and playground-oriented post-login redirects. | `PLAYGROUND=true PROVIDER=Meshery make server-local` |
| `GUEST_MODE` | `false` | Lets a visitor without a session token use Meshery as a guest, identified by a signed `meshery-guest` cookie. A guest can make only a fixed set of read-only requests; any other request that matches a route is answered `401` with error `meshery-server-1555`. A method other than `GET` or `HEAD` that the route does not accept gets the router's own `405`; a `GET` or `HEAD` on such a route falls through to the app shell, which sends the visitor to sign in. Requests that carry a session token are unaffected. Requires `PROVIDER` pinned to a remote provider: the server refuses to start while the Local provider is registered. | `GUEST_MODE=true PROVIDER=Meshery make server` |
| `GUEST_COOKIE_SECRET` | unset (a key is generated at start) | Key that signs guest cookies when `GUEST_MODE` is on; at least 32 bytes, or the server refuses to start. With a generated key, guest sessions end when the server restarts and are not shared between replicas, so set it when running more than one replica. | `GUEST_COOKIE_SECRET=$(openssl rand -hex 32)` |

For anonymous-user URL requirements, see the
[provider login flow]({{< ref "reference/extensibility/providers/index.md" >}}).

The current built-in `PROVIDER_BASE_URLS` default is the list of **active**
providers in [`install/providers.env`](https://github.com/meshery/meshery/blob/master/install/providers.env),
which is the single source of truth propagated to every install artifact by
`make providers-propagate`:

```text
https://cloud.meshery.io,https://perf.smp-spec.io,https://cloud.layer5.io,https://platform.tata-consulting.co.uk,https://collab.eti.cisco.com,https://kickstart.metabit.com,https://provider.od10.in
```

The Helm chart and the Docker Compose file ship this same list. If you pin
`PROVIDER` to a Remote Provider, include that provider's base URL in this list,
or the server cannot resolve the provider at startup and refuses to start. The
built-in `Local` provider (legacy alias `None`) needs no base URL.

## Feature flags and runtime behavior

| Variable | Default | Description | Example |
| --- | --- | --- | --- |
| `DISABLE_OPERATOR` | `false` | Prevents Meshery Server from automatically deploying Meshery Operator into connected clusters. | `DISABLE_OPERATOR=true make server-without-operator` |
| `MESHSYNC_DEFAULT_DEPLOYMENT_MODE` | `embedded` | Default MeshSync deployment mode for Kubernetes connections that do not already specify one. Accepted values are `embedded` and `operator`. | `MESHSYNC_DEFAULT_DEPLOYMENT_MODE=operator` |
| `MESHERY_MANAGED_BROKER_PORTFORWARD` | `true` | Whether Meshery Server tunnels to an operator-mode connection's Meshery Broker through the Kubernetes API when that connection's cluster is not the one Meshery runs in. Set `false` to provide your own path to the Broker. See [Managed port-forward]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#managed-port-forward-automatic" >}}). | `MESHERY_MANAGED_BROKER_PORTFORWARD=false` |
| `SKIP_DOWNLOAD_CONTENT` | `false` | Skips downloading bundled seed content such as patterns and filters before loading local content. | `SKIP_DOWNLOAD_CONTENT=true make server` |
| `SKIP_COMP_GEN` | `false` | Skips background Kubernetes component generation during startup. Explicit API-triggered registration can still run. | `SKIP_COMP_GEN=true make server` |
| `POLICY_EVAL_TIMEOUT` | `3m` | Maximum duration for a single relationship-policy evaluation. Uses Go duration syntax, such as `90s` or `5m`. A value that is not a valid Go duration (such as `300`, which has no unit), or one that is not positive, is ignored with a warning and the default is used. | `POLICY_EVAL_TIMEOUT=5m make server` |
| `MESHERY_CSP` | unset (enforced) | Controls the `Content-Security-Policy` header Meshery Server sends with the UI. `report-only` sends `Content-Security-Policy-Report-Only` instead, so violations are reported in the browser console without blocking anything. `off` (also `false`, `0`, `disabled`) sends no header, for example when a reverse proxy sets its own. Any other value is logged once as unrecognized and the policy stays enforced. | `MESHERY_CSP=report-only make server` |
| `MESHERY_CSP_POLICY` | unset (built-in policy) | Replaces the built-in `Content-Security-Policy` value verbatim. It must be a single line. The built-in policy allows same-origin scripts (plus `unsafe-eval` for provider extensions, Google Tag Manager and Analytics hosts, and path-scoped jsDelivr sources for the Getting Started embed), and adds the origin of the selected remote provider, or of every registered provider before one is chosen. Ignored when `MESHERY_CSP` is `off`; with `report-only` it is sent in the report-only header. | `MESHERY_CSP_POLICY="default-src 'self'; script-src 'self' 'unsafe-eval'"` |

## Build and runtime metadata

The build or deployment pipeline usually injects these variables; end users rarely set them.

| Variable | Default | Description | Example |
| --- | --- | --- | --- |
| `BUILD` | Build-time value; runtime fallback `Not Set` | Meshery Server version string used in server metadata, provider capability requests, and chart selection. | `BUILD=v1.0.0 make server` |
| `COMMITSHA` | Build-time value; runtime fallback `Not Set` | Git commit SHA reported in server metadata. | `COMMITSHA=$(git rev-parse HEAD) make server` |
| `RELEASE_CHANNEL` | Build-time value; runtime fallback `Not Set` | Release channel reported by the server, such as `stable` or `edge`. | `RELEASE_CHANNEL=stable make server` |
| `INSTANCE_ID` | Auto-generated UUID | Unique Meshery instance identifier used in eventing, connection metadata, and system-owned resources. Must be a UUID; it takes precedence over an `INSTANCE_ID` in `server-config.env`. Any other value, including one that is only whitespace or the all-zero UUID, is ignored with a warning, and a new ID is generated. An empty value counts as unset: the ID from `server-config.env` is used, or a new one is generated without a warning. | `INSTANCE_ID=$(uuidgen) make server` |
| `OS` | `meshery` | Value forwarded to remote-provider capability requests so providers can tailor responses to the caller. | `OS=meshery make server` |

## Platform-provided environment variables

Meshery Server reads these values from the hosting environment when they are present. Kubernetes injects `KUBERNETES_SERVICE_HOST` and `KUBERNETES_SERVICE_PORT` into every pod, and `HOME` comes from the process environment, so you rarely need to set any of them yourself.

| Variable | Default | Description | Example |
| --- | --- | --- | --- |
| `KUBERNETES_SERVICE_HOST` | unset | Kubernetes service host used to detect in-cluster execution and to build in-cluster Kubernetes contexts. It identifies the cluster Meshery Server runs in; a connection to any other cluster still gets the managed Broker port-forward. | `KUBERNETES_SERVICE_HOST=10.96.0.1` |
| `KUBERNETES_SERVICE_PORT` | unset | Kubernetes service port paired with `KUBERNETES_SERVICE_HOST` for in-cluster execution. | `KUBERNETES_SERVICE_PORT=443` |
| `HOME` | Inherited from the process environment | Home directory used when Meshery resolves paths under `.meshery/` for local registry/model content. | `HOME=/home/appuser` |

## Common deployment examples

### Local development

```bash
PORT=9081 \
DEBUG=true \
PROVIDER_BASE_URLS=http://localhost:9876 \
ADAPTER_URLS='localhost:10000 localhost:10001' \
make server-local
```

### Docker deployment with a preselected remote provider

```bash
docker run -p 9081:8080 \
  -e PROVIDER=Meshery \
  -e PROVIDER_BASE_URLS=https://cloud.meshery.io \
  -e KUBECONFIG_FOLDER=/home/appuser/.kube \
  meshery/meshery:stable-latest
```

### Kubernetes or ingress-backed deployment

```bash
MESHERY_SERVER_CALLBACK_URL=https://meshery.example.com/api/user/token \
PROVIDER=Meshery \
MESHSYNC_DEFAULT_DEPLOYMENT_MODE=operator
```
