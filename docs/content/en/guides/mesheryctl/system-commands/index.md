---
title: Mesheryctl system commands
categories: [mesheryctl]
description: Use mesheryctl system commands to start, stop, update, and inspect your Meshery deployments.
---

`mesheryctl system` commands manage the Meshery deployment described by your current [context]({{< ref "guides/mesheryctl/working-with-mesheryctl.md" >}}). The commands follow the pattern `mesheryctl system <command> [subcommand] [flags]`. Every `system` command also accepts:

- `-c, --context <name>` to act on a different context for this one command.
- `-y, --yes` to answer yes to every confirmation prompt, which is useful in scripts.

This page shows the commands you use most. For every flag, see the [`mesheryctl system` reference]({{< ref "reference/mesheryctl/_index.md" >}}).

## Start, stop, and restart Meshery

### start

`mesheryctl system start` deploys Meshery to the platform in your current context and opens Meshery UI in your default browser.

On Docker, the command reports that Meshery is running only after Meshery Server answers at the endpoint in your context. If the Meshery container stops during startup, the command prints the Meshery logs and fails with the container's exit code in the error message, unless canceled while reading the logs, in which case it fails with the context error. While starting the containers and waiting for them or the endpoint, pressing Ctrl-C cancels startup and fails the command; a second Ctrl-C terminates immediately. If the server is only slow to start, the command prints a warning and exits with code 0. Run `mesheryctl system status` to check on it later.

<a href="images/start.png"><img class="content-image" alt="mesheryctl system start" src="images/start.png" /></a>

| Flag | What it does |
| --- | --- |
| `--skip-browser` | Prints the Meshery UI URL instead of opening a browser. |
| `--skip-update` | Skips pulling newer Meshery container images. |
| `--reset` | Resets your meshconfig to its default settings before starting. |
| `-p, --platform <docker\|kubernetes>` | Deploys to this platform instead of the one in your context. |
| `--provider <name>` | Enforces this provider instead of the one in your context. |

<a href="images/skipbrowser.png"><img class="content-image" alt="mesheryctl system start --skip-browser" src="images/skipbrowser.png" /></a>

<a href="images/platform.png"><img class="content-image" alt="mesheryctl system start --platform" src="images/platform.png" /></a>

### stop

`mesheryctl system stop` stops Meshery. On Docker, it stops the Meshery containers. On Kubernetes, it uninstalls the Meshery Helm releases and then deletes the `meshery` namespace.

<a href="images/stop.png"><img class="content-image" alt="mesheryctl system stop" src="images/stop.png" /></a>

| Flag | What it does |
| --- | --- |
| `--keep-namespace` | Keeps the `meshery` namespace on Kubernetes. |
| `--reset` | Resets your meshconfig to its default settings after stopping. |
| `--force` | Removes Meshery resources even when a normal stop fails or Meshery does not appear to be running. Use it only when `mesheryctl system stop` cannot stop Meshery. |

<a href="images/keep namespace.png"><img class="content-image" alt="mesheryctl system stop --keep-namespace" src="images/keep namespace.png" /></a>

<a href="images/force stop.png"><img class="content-image" alt="mesheryctl system stop --force" src="images/force stop.png" /></a>

On Kubernetes, `mesheryctl system stop` and `mesheryctl system uninstall` delete the namespace, and with it the PersistentVolumeClaim that holds Meshery's database if you [enabled persistence with Helm]({{< ref "installation/kubernetes/helm.md#keeping-the-database-in-a-persistent-volume" >}}). To keep that data, run `mesheryctl system stop --keep-namespace`, then reinstall with Helm. `mesheryctl system restart`, `channel switch` and `provider switch` also delete it, and have no `--keep-namespace` flag.

### restart

`mesheryctl system restart` runs `stop` and then `start`. Add `--skip-update` to skip pulling newer images, or `--provider <name>` to enforce a provider.

<a href="images/restart.png"><img class="content-image" alt="mesheryctl system restart" src="images/restart.png" /></a>

### delete

`mesheryctl system delete` stops and removes the Meshery containers that Docker Compose created. It applies to Docker deployments only.

On Docker, `stop`, `delete` and `uninstall` keep the `meshery-config` volume, which holds Meshery's database, including stored credentials. To remove that data, run `mesheryctl system uninstall` and then `docker volume rm meshery_meshery-config`. If you ran the Compose file directly, run `docker compose down` for that project instead of `mesheryctl system uninstall`. The volume name then starts with your Compose project name instead of `meshery`. To find it, run `docker volume ls --filter name=meshery-config`.

## Update and reset Meshery

### update

`mesheryctl system update` pulls new Meshery container images and, on Kubernetes, upgrades Meshery to the latest Helm chart for your channel. It updates Meshery Server and its components, not `mesheryctl` itself. Add `--skip-reset` to keep your current manifests and skip the chart upgrade.

<a href="images/system update.png"><img class="content-image" alt="mesheryctl system update" src="images/system update.png" /></a>

### reset

`mesheryctl system reset` resets the current context in your meshconfig to the default settings. It keeps the context's platform, and it asks for confirmation unless you pass `-y`.

<a href="images/reset.png"><img class="content-image" alt="mesheryctl system reset" src="images/reset.png" /></a>

## Inspect a running deployment

### status

`mesheryctl system status` lists Meshery's containers or pods and their state. Add `-v` (`--verbose`) to show more columns.

<a href="images/system status.png"><img class="content-image" alt="mesheryctl system status" src="images/system status.png" /></a>

### logs

`mesheryctl system logs` prints existing Meshery logs. Add `-f` (`--follow`) to continue streaming new entries, or pass a component name to see only its logs. If a component name matches multiple Kubernetes pods, use the full pod name. For example, on a default Docker installation, run `mesheryctl system logs meshery`. To see less output, add `--tail 100` for the last 100 lines of each container, `--since 10m` for the last 10 minutes, or both. On Kubernetes, a container whose logs cannot be opened, such as one that is still waiting to start, is reported with the reason, and the logs of the other containers are still printed. The command then exits with an error, because the output is incomplete.

### dashboard

`mesheryctl system dashboard` opens Meshery UI in your default browser.

<a href="images/system dahboard.png"><img class="content-image" alt="mesheryctl system dashboard" src="images/system dahboard.png" /></a>

| Flag | What it does |
| --- | --- |
| `--skip-browser` | Prints the Meshery UI URL instead of opening a browser. |
| `--port-forward` | Kubernetes only. Forwards a local port to the Meshery Server pod, for clusters where the Meshery service is not reachable from your machine. |
| `-p, --port <port>` | The local port to forward from with `--port-forward`. The default is `9081`. |

<a href="images/dashboard skip.png"><img class="content-image" alt="mesheryctl system dashboard --skip-browser" src="images/dashboard skip.png" /></a>

<a href="images/portforward.png"><img class="content-image" alt="mesheryctl system dashboard --port-forward" src="images/portforward.png" /></a>

### check

`mesheryctl system check` runs health checks on your environment and your Meshery deployment. See [Running system checks]({{< ref "guides/mesheryctl/running-system-checks-using-mesheryctl.md" >}}) for what each check covers.
Use `mesheryctl system doctor` for a consolidated diagnostic across the same
platform-appropriate health checks.

<a href="images/system check.png"><img class="content-image" alt="mesheryctl system check" src="images/system check.png" /></a>

| Flag | What it does |
| --- | --- |
| `--preflight` (or `--pre`) | Checks that your machine is ready to deploy Meshery. |
| `--components` | Checks the Meshery Adapters registered with Meshery Server. |
| `--adapters` | Same as `--components`. |
| `--adapter <name>` | Checks one adapter, for example `meshery-istio` or `meshery-istio:10000`. |
| `--operator` | Kubernetes only. Checks Meshery Operator, MeshSync, and Meshery Broker. |

## Authenticate

`mesheryctl system login` gets a token from a provider, and `mesheryctl system logout` removes it. Use `-p <provider>` to skip the provider prompt. See [Authenticating Meshery via CLI]({{< ref "guides/mesheryctl/authenticate-with-meshery-via-cli/index.md" >}}).

<a href="images/system login.png"><img class="content-image" alt="mesheryctl system login" src="images/system login.png" /></a>

`mesheryctl system token` manages the token entries in your meshconfig: `create`, `delete`, `list`, `set`, and `view`.

## Choose a release channel

| Command | What it does |
| --- | --- |
| `mesheryctl system channel view` | Shows the current context's channel and version. Add `-a` (`--all`) for every context. |
| `mesheryctl system channel set <channel>` | Sets the channel for the current context. The channel is `stable`, `stable-<version>` (for example `stable-v0.9.2`), `edge`, or `edge-latest`. |
| `mesheryctl system channel switch <channel>` | Sets the channel and redeploys Meshery on it. See the [command reference]({{< ref "reference/mesheryctl/system/channel/switch.md" >}}) for what happens when you decline the restart or it fails. |

Both `set` and `switch` require exactly one release channel argument.

<a href="images/channel set.png"><img class="content-image" alt="mesheryctl system channel set" src="images/channel set.png" /></a>

<a href="images/channel view.png"><img class="content-image" alt="mesheryctl system channel view" src="images/channel view.png" /></a>

## Manage contexts

| Command | What it does |
| --- | --- |
| `mesheryctl system context create <name>` | Creates a context with default settings. |
| `mesheryctl system context list` | Lists your contexts and marks the current one. |
| `mesheryctl system context view [name]` | Shows a context's settings. Add `--all` for every context. |
| `mesheryctl system context switch <name>` | Makes another context current. |
| `mesheryctl system context delete <name>` | Deletes a context. Add `-s <name>` to choose the new current context. With `-y`, deleting the current context needs `-s` when more than one other context remains. |

`context create` accepts these flags:

- `-u, --url <url>` sets the Meshery Server URL. The default is `http://localhost:9081`. The URL must start with `http://` or `https://` and include a host name; `localhost:9081` is rejected.
- `-p, --platform <docker|kubernetes>` sets the platform.
- `-a, --components <adapter>` adds a Meshery Adapter to deploy. Repeat it for each adapter.
- `--provider <name>` enforces a provider.
- `-s, --set` makes the new context current.

<a href="images/context create.png"><img class="content-image" alt="mesheryctl system context create" src="images/context create.png" /></a>

<a href="images/context flag.png"><img class="content-image" alt="mesheryctl system context create with flags" src="images/context flag.png" /></a>

<a href="images/context list.png"><img class="content-image" alt="mesheryctl system context list" src="images/context list.png" /></a>

<a href="images/context delete.png"><img class="content-image" alt="mesheryctl system context delete" src="images/context delete.png" /></a>

<a href="images/context view.png"><img class="content-image" alt="mesheryctl system context view" src="images/context view.png" /></a>

## Choose a provider

| Command | What it does |
| --- | --- |
| `mesheryctl system provider list` | Lists the providers Meshery Server offers and the current one. |
| `mesheryctl system provider view` | Shows the provider of the current context. Add `-a` (`--all`) for every context. |
| `mesheryctl system provider set <provider>` | Enforces a provider for the current context. Add `-f` (`--force`) to skip the check that the provider exists. |
| `mesheryctl system provider switch <provider>` | Enforces a provider and redeploys Meshery. The provider is saved when the restart begins to start Meshery, even if the deployment then fails, so declining the restart prompt keeps the current provider. |
| `mesheryctl system provider reset` | Clears the enforced provider so that Meshery UI asks you to choose one on its next start. |

Both `set` and `switch` require exactly one nonblank provider name and trim surrounding whitespace.

<a href="images/pro list.png"><img class="content-image" alt="mesheryctl system provider list" src="images/pro list.png" /></a>

<a href="images/pro view.png"><img class="content-image" alt="mesheryctl system provider view" src="images/pro view.png" /></a>

<a href="images/pro set.png"><img class="content-image" alt="mesheryctl system provider set" src="images/pro set.png" /></a>

<a href="images/pro switch.png"><img class="content-image" alt="mesheryctl system provider switch" src="images/pro switch.png" /></a>
