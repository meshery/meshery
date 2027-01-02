---
title: Running system checks using Meshery CLI
categories: [mesheryctl]
description: Run pre-flight and post-deployment system health checks using Meshery's CLI, mesheryctl.
---

`mesheryctl system check` verifies that your machine is ready to deploy Meshery and that an existing Meshery deployment is healthy. Run it before you deploy Meshery, and again whenever Meshery misbehaves.

Run `mesheryctl system check --help` to see every flag, or see the [`mesheryctl system check` reference]({{< ref "reference/mesheryctl/_index.md" >}}).

## Check your machine before you deploy

Run the pre-deployment checks with `--preflight` (or its alias `--pre`):

```bash
mesheryctl system check --preflight
```

`mesheryctl` runs these checks:

- **Docker:** Docker is running and `docker-compose` is available.
- **Kubernetes API:** `mesheryctl` can create a Kubernetes client from your kubeconfig and query the Kubernetes API.
- **Kubernetes version:** your cluster and `kubectl` meet Meshery's minimum versions.

It ends with `Meshery prerequisites met` or `Meshery prerequisites not met`. Only the checks for your context's platform count toward that result. For example, a failed Kubernetes check does not fail the preflight when your context's platform is `docker`.

When the prerequisites are not met, the command also exits with a non-zero status and error `mesheryctl-1279`, so a script or CI job can stop before it deploys Meshery:

```bash
mesheryctl system check --preflight && mesheryctl system start
```

## Check a running deployment

Run `mesheryctl system check` with no flags after you deploy Meshery:

```bash
mesheryctl system check
```

`mesheryctl` runs the checks that match your context's platform:

- **Docker platform:** the Docker checks.
- **Kubernetes platform:** the Kubernetes API and version checks, plus the Meshery Operator checks. Meshery Operator, MeshSync, and Meshery Broker each need at least one pod in the `Running` phase with `Ready=True`. The `meshery-broker` custom resource must also report both internal and external addresses under `status.endpoint`.
- **Both platforms:**
  - **Meshery version:** Meshery Server and `mesheryctl` are on the latest release.
  - **Meshery components:** Meshery reports the status of each Meshery Adapter that is registered with Meshery Server. Adapters are optional, so an unavailable adapter list or an unreachable adapter is reported as a warning and does not fail the check.

## Diagnose a running deployment

For a consolidated diagnostic, run:

```bash
mesheryctl system doctor
```

Both `system check` and `system doctor` allow 10 seconds per request for the server version, GitHub release tags, session data, and each adapter probe.

If Meshery Server returns malformed version data, `mesheryctl system check` without flags exits with a non-zero status. `mesheryctl system doctor` counts the error in its verdict and continues with the CLI version check. Like the full check, doctor reports an unavailable adapter list or an unreachable adapter as a warning, not a failure.

Use `--platform docker` or `--platform kubernetes` to override the active
context's platform for this run. See the
[doctor reference]({{< ref "reference/mesheryctl/system/doctor.md" >}})
for the checks and verdict.

Use `--output-format json` (or `yaml`) to print the result as a machine-readable
document on stdout, for example `mesheryctl system doctor -o json`. The exit
status is still non-zero when issues are found.

If doctor cannot start the checks at all (for example an unsupported platform), it prints a normal error and writes no JSON or YAML document to stdout.

## Check one part of a deployment

Each of these flags runs only its own check:

| To check | Run |
| --- | --- |
| Every registered Meshery Adapter | `mesheryctl system check --adapters` (or `--components`) |
| One Meshery Adapter | `mesheryctl system check --adapter meshery-istio`, or include the port: `--adapter meshery-istio:10000` |
| Meshery Operator, MeshSync, and Meshery Broker (Kubernetes only) | `mesheryctl system check --operator` |

For each component in the `meshery` namespace, one non-terminating pod in
the `Running` phase with `Ready=True` is enough. The check ignores
Job pods (including Helm hooks) and Meshery Server pods, even when their
names resemble a component's name.

The check fails if no ready Meshery Operator pod is controlled by a
ReplicaSet. The check looks for the standard pod name (`meshery-operator`
after removing generated suffixes) or the label
`app.kubernetes.io/name=meshery-operator`. The image repository determines
when the check requires one of these identifiers.

- Stock images (`meshery/meshery-operator` or `docker.io/meshery/meshery-operator`)
  match with any command, even without either identifier.
- Mirrors whose repository ends in `/meshery/meshery-operator` match with any
  command if either identifier is present. If neither identifier is present, the
  container must be named `manager` and its `command` must be exactly `["/manager"]`.
- Other custom mirror paths, such as `registry.example.com/platform/operator`,
  require at least one identifier and a container `command` of exactly
  `["/manager"]`. The container name alone cannot identify the Operator.

When the exact command is required, put additional flags in `args`. For example,
use `command: ["/manager"]` and `args: ["--enable-leader-election"]`.
Using `command: ["/manager", "--enable-leader-election"]` fails this check.

After the Operator passes, the check counts a failure for each dependency with
no ready pods. A ready Broker pod also triggers a check of the Broker custom
resource's advertised endpoints.

The adapter checks ask Meshery Server for your session, so log in with `mesheryctl system login` first. If the session request times out, `--components`, `--adapters`, and `--adapter` fail, while the full check and doctor report a warning. Unlike the full check and doctor, these explicit adapter checks are strict: an unreachable adapter counts as a failure.

## FAQ

### `mesheryctl system check --preflight` says Kubernetes is missing, but it also says "Meshery prerequisites met". Is that all right?

Yes, if your context's platform is `docker`. Meshery runs on Docker alone. You need a Kubernetes cluster only to manage Kubernetes infrastructure with Meshery.

### The preflight passed, but Meshery doesn't start. What should I do?

Check the installation steps for your platform in [Installation]({{< ref "installation/_index.md" >}}), then see [Troubleshooting Meshery Installations]({{< ref "guides/troubleshooting/installation/index.md" >}}).

### Do I need a Kubernetes cluster, or is a Docker host enough?

[Performance management]({{< ref "guides/performance-management/managing-performance/index.md" >}}) works without a Kubernetes cluster. Managing cloud native infrastructure needs at least one Kubernetes cluster connected to Meshery.

### What does Meshery need in production?

See [Production Deployments]({{< ref "installation/production/_index.md" >}}).

### Do I need any add-ons to pass the checks?

Preflight checks require no Meshery add-ons. For a running deployment, see [the checks for your platform](#check-a-running-deployment), including the component requirements for Kubernetes.

### What if `mesheryctl system check --components` reports that `auth.json` does not exist?

The check stops before contacting Meshery Server because it cannot find the token file. Run `mesheryctl system login` to get a token, then run the check again. See [Authenticating Meshery via CLI]({{< ref "guides/mesheryctl/authenticate-with-meshery-via-cli/index.md" >}}).

### My Kubernetes cluster is running, but Meshery can't reach it and the checks fail. What should I do?

Connect the cluster to Meshery. In Meshery UI, click **Add Cluster** in the context switcher, or go to **Lifecycle** > **Connections** and create a Kubernetes connection, then import your kubeconfig. For CLI instructions, including the EKS registration limitation, see [Registering Connections from the CLI]({{< ref "guides/infrastructure-management/registering-a-connection.md#registering-connections-from-the-cli" >}}).

### The Meshery version check says "CLI is not up-to-date". Should I update mesheryctl often?

Yes. Keep `mesheryctl` on the same release as Meshery Server, and update both together. See [Upgrading Meshery]({{< ref "installation/upgrades/index.md" >}}).

### Should Meshery be running when I run the checks?

Yes, for every check except `--preflight`. The version, adapter, and operator checks all talk to a running Meshery deployment.

### What versions of Kubernetes and kubectl does Meshery need?

Use a Kubernetes minor release that upstream still supports, and keep `kubectl` within the [version skew policy](https://kubernetes.io/releases/version-skew-policy/) of your cluster. See the [Kubernetes release history](https://kubernetes.io/releases/) for the supported releases.

### Only some Meshery Adapters show up in the check. Is that a problem?

No. The check covers only the adapters that are registered with Meshery Server, and the default context deploys none. To deploy more, see [Multiple Adapters]({{< ref "installation/advanced/multiple-adapters.md" >}}).

### I started Meshery fresh, and every adapter check fails. What should I do?

Connect a Kubernetes cluster to Meshery as described above, then run the check again. If it still fails, [open an issue](https://github.com/meshery/meshery/issues).

{{< related-discussions tag="mesheryctl" >}}
