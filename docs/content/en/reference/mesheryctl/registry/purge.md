---
title: mesheryctl-registry-purge
display_title: false
command: registry
subcommand: purge
categories: [mesheryctl-registry]
aliases:
- /reference/references/mesheryctl/registry/purge/
---

# mesheryctl registry purge

Prune old model version directories

## Synopsis

Prune older versions of Meshery Models under ./models, retaining only the most recent --retain versions of each model.

Only version directories containing a model definition are counted toward retention or removed.
The definition must be a regular model.json or model.yaml file directly in the version directory
or one level below it in a directory named with a full semantic version (such as v1.0.0).
Outer version directory names must also be full semantic versions. Unrelated names, permission-denied
outer version directories, and unreadable nested version directories are ignored.

Prerequisite: Execute this command from the root of a meshery/meshery repo fork; it operates on the "./models" directory relative to the current working directory.

The "kubernetes" and "meshery-core" models are always excluded from purging, regardless of flags. Use --exclude to skip additional models.
When ./models exists, every other non-empty name in --exclude must match a model folder under it. An unknown name rejects the purge and no directories are deleted. If ./models is missing, the command exits without validating --exclude.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge [flags]

</div>
</div>
</pre> 

## Examples

Retain only the latest version of every model (default).
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge

</div>
</div>
</pre> 

Retain the 3 most recent versions of every model.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge --retain 3

</div>
</div>
</pre> 

Preview what would be removed without deleting anything.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge --dry-run

</div>
</div>
</pre> 

Additionally skip specific models.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge --exclude aws-ec2-controller,cilium

</div>
</div>
</pre> 

Skip the confirmation prompt.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry purge --retain 2 -y

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --dry-run          print what would be removed without deleting anything
      --exclude string   comma-delimited list of model names to exclude; names other than the always-excluded models must match a folder under ./models
  -h, --help             help for purge
      --retain int       number of most-recent versions to retain per model (default 1)
  -y, --yes              (optional) assume yes for user interactive prompts.

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
