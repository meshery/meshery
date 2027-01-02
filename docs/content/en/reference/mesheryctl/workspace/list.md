---
title: mesheryctl-workspace-list
display_title: false
command: workspace
subcommand: list
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/list/
---

# mesheryctl workspace list

List registered workspaces

## Synopsis

List name of all registered workspaces

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace list [flags]

</div>
</div>
</pre> 

## Examples

List of workspaces under a specific organization
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace list --orgId [orgId]

</div>
</div>
</pre> 

List of workspaces under a specific organization for a specified page
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace list --orgId [orgId] --page [page-number]

</div>
</div>
</pre> 

Display number of available workspaces under a specific organization
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace list --orgId [orgId] --count

</div>
</div>
</pre> 

List only the workspaces whose name contains a text
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace list --orgId [orgId] --search [text]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --count           total number of registered workspaces
  -h, --help            help for list
  -o, --orgId string    Organization ID
      --page int        page number for paginated results. (default: 1) (default 1)
      --pagesize int    number of items to be displayed per page for paginated results. (default: 10, max limit: 100) (default 10)
      --search string   (optional) list only the workspaces whose name contains this text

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
