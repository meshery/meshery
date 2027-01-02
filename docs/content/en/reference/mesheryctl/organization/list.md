---
title: mesheryctl-organization-list
display_title: false
command: organization
subcommand: list
categories: [mesheryctl-organization]
aliases:
- /reference/references/mesheryctl/organization/list/
---

# mesheryctl organization list

List registered organizations

## Synopsis

List all registered organizations with their id, name and date of creation. Organization will be returned based on provider you logged in.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl organization list [flags]

</div>
</div>
</pre> 

## Examples

list all organizations
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl organization list

</div>
</div>
</pre> 

list organizations for a specified page
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl organization list --page [page-number]

</div>
</div>
</pre> 

Display number of available organizations
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl organization list --count

</div>
</div>
</pre> 

List only the organizations whose name contains a text
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl organization list --search [text]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --count           total number of registered orgs
  -h, --help            help for list
  -p, --page int        (optional) Page number of paginated results (default 1)
  -s, --pagesize int    (optional) Number of organizations per page (default 10)
      --search string   (optional) list only the organizations whose name contains this text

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
