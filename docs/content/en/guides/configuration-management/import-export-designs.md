---
title: Importing and Exporting Designs
description: Manage and transfer Meshery designs seamlessly through import and export using CLI and UI.
aliases:
- /guides/configuration-management/importing-designs
- /guides/configuration-management/import-export-a-design/import-export-designs
- /extensions/importing-a-design
- /extensions/importing-an-application
display_title: false
---

# Importing and Exporting Designs

Import a design to bring infrastructure configuration you already have into Meshery. Export a design to back it up, move it to another Meshery Server, or use it outside Meshery.

A [design]({{< ref "concepts/logical/designs.md" >}}) holds **components**, such as Deployments and Services, and the **relationships** between them.

## What happens when you import

You can import any of these formats:

- Meshery Design (YAML, or an OCI image exported from Meshery)
- Kubernetes manifest (YAML)
- Helm chart (`.tgz` archive)
- Docker Compose file
- Kustomize package (archive)

Meshery Server identifies the format from the file itself. It converts Helm charts, Docker Compose files, and Kustomize packages to a Kubernetes manifest, matches each resource's `apiVersion` and `kind` to a component in the registry, builds a design from the matched components, and saves the design. Importing does not deploy anything. Deploy the design afterward from Meshery UI or with `mesheryctl design deploy`.

## Import a Kubernetes manifest from Kanvas

If you already have a Kubernetes manifest, you can open it directly on a blank canvas in the [Meshery Playground]({{< ref "installation/playground.md" >}}).

1. Open **Kanvas** and select **Drop file or browse...** on the blank canvas.
2. Enter a **Design File Name** and select **File Upload** under **Upload Method**.
3. Choose your local YAML file and click **Import**.
4. Check the design name and the components on the canvas. For example, a YAML file containing a Deployment and a Service separated by `---` should show both resources.

## Import a design

{{< tabs id="import-design-tabs" >}}
Meshery UI | fa fa-desktop

1. Go to **Configuration** > **Designs** and click **Import Design**.
2. Enter a **Design Name**.
3. Choose an **Upload method**:
    - **File Upload**, then pick the file from your computer.
    - **URL Import**, then enter a direct URL to the file, for example `https://raw.githubusercontent.com/<org>/<repo>/main/app.yaml`. The URL must return the file itself, not a web page.
4. Click **Import**.

<!-- tab -->
mesheryctl | fa fa-terminal

```bash
mesheryctl design import -f <path-or-URL> [-n <design-name>]
```

- `-f` is a local path or a direct `http`/`https` URL (case-insensitive) with a host name. Paths without `://` and Windows drive paths are treated as local files.
- `-n` names the design (leading and trailing whitespace is trimmed, and blank values are rejected when passed). Without it, `mesheryctl` uses the file name, which must be present in a URL's path.
- `-s` / `--source-type` is deprecated and ignored because Meshery Server detects the format automatically.

URL import restrictions and limits are documented in
[Remote URL imports]({{< ref "installation/production/security-hardening.md#remote-url-imports" >}}).

For example, to import a Kubernetes manifest:

```bash
mesheryctl design import -f ./app-deployment.yaml -n my-app
```

`mesheryctl` prints the new design's name and an ID shortened to eight characters.
To inspect the imported design by name, save the API response as JSON:

```bash
mesheryctl design view my-app -o json > my-app.json
```

The `patternFile` field in `my-app.json` holds the design as a YAML string.

[`mesheryctl design view`]({{< ref "reference/mesheryctl/design/view.md" >}})
checks ID prefixes before names. You can use the eight-character prefix from
the import if it uniquely identifies the design. If the name is a UUID,
matches an ID prefix, or belongs to several designs, run `mesheryctl design list`
to find the full design ID.

To skip the list lookup, replace `my-app` with the full UUID or `--id <uuid>`.
Both forms accept UUIDs with or without hyphens and reject an all-zero UUID
before sending a request. A full UUID always selects by ID. If the server
returns 404, the command reports the error without searching by name.
You cannot combine `--id` with a positional argument or `--all`.

The counts go to standard error, so they stay in the terminal and out of the
JSON file. For a single Deployment with no relationships, the terminal shows:

```text
Components: 1, Relationships: 0
```

If the saved design omits both `components` and `relationships`, the command
prints no summary. If it omits just one, that count reads `not provided`.

{{< /tabs >}}

### Disabled resources in a Helm chart

**I have `worker.enabled` set to `false` in my values file. If I can see the
worker in my design does that mean I'm going to end up deploying it too?**

What does it say under status? If it's `ignored` you can leave it there.
If you do want it, change it to `enabled` before you deploy.

There may be more than one thing to enable. Where does the worker get
its settings from? If it's a ConfigMap, do you have a copy of it
in the same namespace already? If you haven't, enable that one too. Go
through the rest of the worker's dependencies the same way. You only
have to import the chart once.

| Worker status | Deploy | Undeploy |
| --- | --- | --- |
| `ignored` | Skipped | Skipped |
| `enabled` | Included | Included |

**I want to leave the worker running in shop. Do I have to set
anything else to `ignored`?**

Is shop one of the components in the design? If you want to keep
the worker you'll have to keep shop too. Try a dry run of the
undeploy. Did you get the Namespace back? Set that one to `ignored`
as well. Deleting shop will take the worker down with it.

**I've imported the chart and there's no worker. Will it show up if I open
the design again?**

No. Did the import end with a warning that some disabled resources
may be missing? Open the notification to see why. `mesheryctl design
import`, `design apply -f` and `design deploy -f` print the same
warning. You can also look
for `metadata.helmDiscoveryIncomplete` in the design.
Did you get `true` there? See how far you get with `helm template`
and the same settings in the values file. Say you can turn on
the worker but as soon as you set `debugging.enabled` to `true`
Helm wants to know where to put the log. Was it set to `false`
when you imported the chart? If so Meshery tries it too. You'd get
the flag in that case, even if you got the worker too.

You can import the same chart more than once. Give the new design
a different name so you can tell it apart from the one you've
been editing.

| Search limit per chart import | Maximum |
| --- | --- |
| Time waiting for optional renders | 20 seconds |
| Extra nodes copied from YAML aliases in Lists | 400,000 |
| Text copied from YAML aliases in Lists | 10 MiB |

**Both workers use the same ConfigMap. Why didn't I get either of them?**

Turn on one worker in the values file and run `helm template`. What's
in the ConfigMap? Now turn that worker off and try the other one.
Did you get a different set of keys under the same name in the same
namespace? Which copy would you keep?

There's one more thing to check. Did you have that ConfigMap to start
with? If you did, that's the copy you get to keep. You can try each
worker in turn and leave out any that change it. That's what Meshery
does too. You won't get `metadata.helmDiscoveryIncomplete` on that
account.

If you didn't have it to start with and the two copies disagree,
you get the defaults and `metadata.helmDiscoveryIncomplete` will be set
to `true`. If both workers get the same ConfigMap, you'll see both
workers and just the one ConfigMap in the design.

**What if I already had the ConfigMap and I got the flag anyway?**

Look for the name of the ConfigMap under `metadata` in the
output of `helm template`. Say you started with one copy of
`settings`. Does turning on the worker give you a second one?
Have a look at the namespace on each. If one says `default` and
the other leaves it out you've got two copies in the same
namespace. If they disagree, Meshery keeps the defaults and
sets `metadata.helmDiscoveryIncomplete` to `true`.

**I can't find `helmDiscoveryIncomplete` either. What am I missing?**

How many things did you have to turn on to get the worker to show up in
`helm template`? Say you had to put both `jobs.enabled` and
`worker.enabled` in the values file and set them to `true`. Meshery tries
one at a time. With both off it can get to the end without finding the
worker or setting `helmDiscoveryIncomplete`. Try importing the chart with
just `jobs.enabled` turned on.

**I only had to turn on `worker.enabled`. Why didn't I get the worker?**

Have a look at the other Deployment in the output of `helm template`.
What image did you get for the API with `worker.enabled` set to `false`?
Try it again with `true`. Did the tag change? You can't get the worker
that way and keep the API the way it was. Meshery leaves the worker
out in that case. The same goes for a chart where the API disappears
altogether. If it's the second image you want, import the chart with
`worker.enabled` set to `true`.

**Why did my dry run fail when I ignored the worker?**

Have a look at `dependsOn` on the API. If you've got `dependsOn: [worker]`
there, both the dry run and the deployment will fail before Meshery deploys
the API. Enable the worker. If you do not want to run it, make sure the API
can run on its own before you remove the dependency.

**What if it's the worker that needs the API?**

Say you've got `dependsOn: [api]` on the worker. You deployed both of
them and then set the worker to `ignored`. Try a dry run of the undeploy.
It'll stop before removing anything. The worker could still be running
and you'd be taking the API away from it. If you want to take them both
down, enable the worker again first.

**My API takes the name of a namespace from the worker. If I ignore the
worker, will I still be able to undeploy the API?**

Yes. Make sure the namespace in the design is still the one you deployed
to. Meshery will read it from the worker when you undeploy the API. If you
want to deploy the API again, you'll need to supply the namespace or
enable the worker.

**I've downloaded the same design twice. Why is the image tag different?**

Check what's stored with the design. Is it just the chart? In that case
Meshery runs the templates with the default values on each download.
Does the chart make up a name for the worker too? If the name changes,
the component ID changes with it. If you want to deploy the one you
checked, keep that file.

**I have both the worker and a Secret under `worker.enabled`. How come I
only got the worker?**

Was `worker.enabled` set to `false` when you imported the chart? In that
case you won't find the Secret in the design, even after you enable the
worker. You'll have to provide it yourself, in the same namespace, before
you deploy the worker.

**Can someone I share my design with see the password I put in an
environment variable on the worker?**

Yes. If you can see the worker in your design so can they, right down to
the value you put in there. The same goes for a ConfigMap. Keep the
password out of the chart altogether and use `secretKeyRef` to refer to a
Secret you already have on the cluster.

**What happens to my worker if I go back to an older Meshery Server?**

It might get deployed. If you do have to go back, download the Kubernetes
Manifest before you switch servers. Have a look at the contents of the
file. You should see the API in there and no worker. Check the namespace
too. You'll lose the `dependsOn` list on export, so make sure you can
deploy what's left on its own before you import it as a new design.

Deploy the new design. You still have the original and it still has the
worker in it. Don't deploy that one on the older server.

### Import a Kustomize package

To import a Kustomize package, upload a `.zip`, `.tar`, `.tar.gz`, or `.tgz` archive with a file named `kustomization.yaml` at the root of the archive. Include the files it references in the same archive. For example:

```text
kustomization.yaml
deployment.yaml
service.yaml
```

You can also import the archive from a direct URL. Meshery downloads the file and takes its name from the response's `Content-Disposition` header or the last segment of the URL, so make sure that name ends in `.zip`, `.tar`, `.tar.gz`, or `.tgz`.

## Export a design

{{< tabs id="export-design-tabs" >}}
Meshery UI | fa fa-desktop

1. Go to **Configuration** > **Designs**.
2. Click **Download** on the design you want to export.
3. Click the download icon next to the format you want:

| Format | What you get |
| --- | --- |
| **Meshery Design (yaml)** | A complete Meshery design, including embedded images. Use it for backups or to move a design to another Meshery Server without losing anything. |
| **Meshery Design (OCI image)** | The design as an OCI image that you can push to and pull from a container registry. |
| **Kubernetes Manifest (yaml)** | The design's Kubernetes resources as a plain manifest, for use with `kubectl` or other tools. |
| **Helm Chart (tar.gz)** | The design's deployable Kubernetes resources packaged as a Helm chart. |

The Designs page shows a progress indicator while retrieving a design from either the grid or table view and announces success only after retrieval finishes. This notification means the file was passed to the browser for saving; it does not confirm that it was saved to disk. When downloading multiple designs from a workspace, the progress indicator stays visible until every retrieval finishes or fails, and only successful retrievals produce success notifications.

<!-- tab -->
mesheryctl | fa fa-terminal

```bash
mesheryctl design export <design-name-or-ID> [--type <type>] [-o <directory>]
```

- `--type` is one of:
    - `current` (default): the design as Meshery stores it now.
    - `original`: the file you originally imported, such as a Helm chart, a manifest, or an OCI image archive. A design you created in Meshery has no imported file, so you get the Meshery design YAML instead.
    - `oci`: the design as an OCI image.
- `-o` is the directory to save the file in. The default is the current directory.

If your design name matches multiple results, `mesheryctl` prompts you to choose a design. The **Owner** column shows the owner's name when available and `N/A` when the name is missing or the owner profile lookup fails.

For `--type original`, `mesheryctl` saves the original OCI archive bytes as a `.tar` file when Meshery Server responds with `application/tar` or `application/x-tar`. Both `--type original` and `--type oci` use numbered `.tar` filenames such as `my-app_ef1234567890(1).tar` when a name is already taken. Long design names may be shortened in the filename so you can reimport the archive directly.

If an older Meshery Server reports the archive as YAML, `mesheryctl` saves the same bytes with a `.yaml` extension. Rename the file to a short `.tar` filename such as `source.tar` before reimporting it.

Run the command for the format you need:

```bash
# Export the current Meshery design as YAML.
mesheryctl design export my-app --type current

# Export the current design as an OCI image.
mesheryctl design export my-app --type oci

# Retrieve the source file for a design imported from a Helm chart.
mesheryctl design export my-helm-design --type original
```

To reimport a numbered export, put single quotes around the path. Use the same quoting for numbered Helm (`.tar.gz`) and YAML (`.yaml`) exports.

```bash
mesheryctl design import -f './exports/my-app_ef1234567890(1).tar'
```

To export a design as a Helm chart or a Kubernetes manifest, use Meshery UI.
{{< /tabs >}}

## See also

- [Publishing to the Meshery Catalog]({{< ref "concepts/architecture/catalog/index.md#publish-a-design-to-the-meshery-catalog" >}})
- [Creating a Meshery Design]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}})
- [`mesheryctl design` reference]({{< ref "reference/mesheryctl/design/_index.md" >}})
