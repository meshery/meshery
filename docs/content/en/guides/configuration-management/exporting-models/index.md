---
title: Exporting Models
description: Export a Meshery Model as an OCI image or a compressed archive.
categories: [configuration]
---

Export a registered [Model]({{< ref "concepts/logical/models/index.md" >}}) to back it up, inspect its definitions, or move it to another Meshery Server. The export contains the model definition and, unless you leave them out, its [components]({{< ref "concepts/logical/components.md" >}}) and [relationships]({{< ref "concepts/logical/relationships/index.md" >}}).

If Meshery Server cannot write the model, component, or relationship definitions, the export fails with an HTTP 500 error instead of returning an incomplete archive.

## Export a model with Meshery CLI

You need [`mesheryctl` installed]({{< ref "installation/mesheryctl/_index.md" >}}) and logged in to your Meshery Server.

Run:

```bash
mesheryctl model export <model-name>
```

To select a model by ID instead, run `mesheryctl model export --model-id <model-id>`. Provide either a model name or `--model-id`, not both.

A model name matches exactly first; partial matching is used only when no model has that exact name. If more than one model matches, the command fails and lists every candidate, so you can retry with an exact name, `--version`, or `--model-id`.

By default, `mesheryctl` writes an OCI image with YAML definitions to the current directory. Change that with these flags:

| Flag | What it does |
| --- | --- |
| `--model-id <model-id>` | Export the model with this ID instead of selecting it by name. Mutually exclusive with `<model-name>`. |
| `-o, --output-type <oci\|tar>` | Package as an OCI image (`oci`, the default) or a compressed archive (`tar`). |
| `-t, --output-format <yaml\|json>` | Write the definitions as YAML (the default) or JSON. |
| `-l, --output-location <dir>` | Write the file to this directory instead of the current one. |
| `--version <X.Y.Z\|vX.Y.Z>` | Export this exact registered version of the model. The file name includes the version, for example `istio-base-1.16.0.tar`. |
| `-c, --discard-components` | Leave out the components. |
| `-r, --discard-relationships` | Leave out the relationships. |

For example:

```bash
# OCI image with JSON definitions
mesheryctl model export istio-base -t json

# Compressed archive of the registered istio-base version 1.16.0 in ./exports
mesheryctl model export istio-base -o tar --version 1.16.0 -l ./exports

# Only the model definition
mesheryctl model export istio-base --discard-components --discard-relationships
```

### Replacing an archive

See [Replacing saved output]({{< ref "reference/mesheryctl/_index.md#replacing-saved-output" >}}) for destination permissions, platform restrictions, and recovery after a failed replacement.

## Export a model with Meshery UI

1. Open the Registry. Click your avatar in the top right and choose **Registry**, or go to **Settings** > **Registry**.

    <a href="../images/Registry.png"><img alt="Registry-Navigator" style="max-width:500px;width:100%;height:auto;" src="../images/Registry.png" /></a>

2. On the **Models** tab, select the model. To export a specific version, select that version.
3. Click **Export**. Meshery downloads the model as an OCI image.

<a href="./images/ExportModel.gif"><img alt="Export-Model" style="max-width:500px;width:100%;height:auto;" src="./images/ExportModel.gif" /></a>

## Next steps

- Import the exported model into another Meshery Server. See [Importing Models]({{< ref "guides/configuration-management/importing-models/index.md" >}}).
- Push the OCI image to a container registry. See [Push or Pull a Model Image]({{< ref "guides/configuration-management/push-pull-model-image.md" >}}).
