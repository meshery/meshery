---
title: mesheryctl-workspace-environment
display_title: false
command: workspace
subcommand: environment
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/environment/
---

# mesheryctl workspace environment

List, add and remove the environments of a workspace

## Synopsis

List the environments of a workspace, add an environment to it, or remove one from it.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment [flags]

</div>
</div>
</pre> 

## Examples

List the environments of a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment list [workspaceId]

</div>
</div>
</pre> 

Add an environment to a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment add [workspaceId] [environmentId]

</div>
</div>
</pre> 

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
  -h, --help   help for environment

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
