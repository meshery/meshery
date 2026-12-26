---
title: mesheryctl-workspace-environment-list
display_title: false
command: workspace
subcommand: environment
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/environment/list/
---

# mesheryctl workspace environment list

List the environments of a workspace

## Synopsis

List the environments of a workspace.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment list [workspaceId] [flags]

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

List a specific page of the environments of a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace environment list [workspaceId] --page 2 --pagesize 5

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for list
  -p, --page int       Page number (default 1)
      --pagesize int   Number of environments per page (max 100) (default 10)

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
