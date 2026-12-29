---
title: mesheryctl-workspace-design
display_title: false
command: workspace
subcommand: design
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/design/
---

# mesheryctl workspace design

List, add and remove the designs of a workspace

## Synopsis

List the designs of a workspace, add a design to it, or remove one from it.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace design [flags]

</div>
</div>
</pre> 

## Examples

List the designs of a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace design list [workspaceId]

</div>
</div>
</pre> 

Add a design to a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace design add [workspaceId] [designId]

</div>
</div>
</pre> 

Remove a design from a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace design remove [workspaceId] [designId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for design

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
