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

`model export` and `model build` write a temporary file beside the destination before replacing it, so the destination directory must allow file creation and renaming. If the destination is a symbolic link, the commands follow it and write beside its target. An existing archive must be a writable regular file.

On Linux, replacement requires a file with one hard link and preserves its owner, group, mode, and supported extended attributes. Security namespace attributes are preserved on a best-effort basis: filesystem or security policy may prevent changes to them without preventing replacement. On macOS, replacement also requires a file with one hard link and preserves owner, group, and POSIX mode, refusing replacement if ownership cannot be preserved. Builds with cgo refuse replacement if the existing archive has a native access control list (ACL) or its ACL cannot be inspected; builds without cgo refuse replacement of any existing archive. New archives are allowed in both cases. With cgo, the destination directory's inherited ACL is applied to a new archive before publication; without cgo, the temporary file is created in the destination directory and inherits its ACL while being written. On FreeBSD, OpenBSD, NetBSD, DragonFly BSD, AIX, and Solaris, replacement of an existing archive is refused because the command cannot guarantee preservation of native ACLs. On Windows, replacement preserves the destination's discretionary ACL (DACL); ownership, audit ACLs, and hard links are not guaranteed to be preserved. On Windows, staged data remains private to the current user and SYSTEM while writing. A successfully published new archive inherits permissions from the destination directory. A crash after publishing a new archive but before enabling directory inheritance can leave the archive with restrictive permissions.

If writing or replacing the archive fails, the existing destination is normally left unchanged, and the temporary file is removed where possible. On Windows, if replacement fails and restoring the original also fails, the error reports the retained backup's location. A successful replacement can also leave a backup if its removal fails; the command prints a warning with its location.

The commands check whether the destination or its symbolic-link target changed before replacement, but this check and the final rename are not atomic. Avoid concurrent writes or permission changes to the same destination. Data is synced before rename; the containing directory is not synced, so a crash may still affect rename durability.

## Export a model with Meshery UI

1. Open the Registry. Click your avatar in the top right and choose **Registry**, or go to **Settings** > **Registry**.

    <a href="../images/Registry.png"><img alt="Registry-Navigator" style="max-width:500px;width:100%;height:auto;" src="../images/Registry.png" /></a>

2. On the **Models** tab, select the model. To export a specific version, select that version.
3. Click **Export**. Meshery downloads the model as an OCI image.

<a href="./images/ExportModel.gif"><img alt="Export-Model" style="max-width:500px;width:100%;height:auto;" src="./images/ExportModel.gif" /></a>

## Next steps

- Import the exported model into another Meshery Server. See [Importing Models]({{< ref "guides/configuration-management/importing-models/index.md" >}}).
- Push the OCI image to a container registry. See [Push or Pull a Model Image]({{< ref "guides/configuration-management/push-pull-model-image.md" >}}).
