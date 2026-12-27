---
title: mesheryctl-workspace-environment-remove
display_title: false
command: workspace
subcommand: environment
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/environment/remove/
---

# mesheryctl workspace environment remove

Remove an environment from a workspace

## Synopsis

Remove an environment from a workspace. The environment itself is not deleted.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment remove [workspaceId] [environmentId] [flags]

</div>
</div>
</pre> 

## Examples

Remove an environment from a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment remove [workspaceId] [environmentId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for remove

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
