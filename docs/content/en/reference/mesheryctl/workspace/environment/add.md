---
title: mesheryctl-workspace-environment-add
display_title: false
command: workspace
subcommand: environment
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/environment/add/
---

# mesheryctl workspace environment add

Add an environment to a workspace

## Synopsis

Add an environment to a workspace.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment add [workspaceId] [environmentId] [flags]

</div>
</div>
</pre> 

## Examples

Add an environment to a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment add [workspaceId] [environmentId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for add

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
