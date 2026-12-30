---
title: mesheryctl-environment-list
display_title: false
command: environment
subcommand: list
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/list/
---

# mesheryctl environment list

List registered environments

## Synopsis

List detailed information about registered environments.

JSON and YAML output show one page at a time. An empty page is valid.
A top-level null or extra data after the page produces an error on stderr
and leaves stdout empty.

JSON and YAML preserve the exact value of numbers, including integers
beyond the 64-bit range.


<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list [flags]

</div>
</div>
</pre> 

## Examples

List all registered environments
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId]

</div>
</div>
</pre> 

List count of all registered environments
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --count

</div>
</div>
</pre> 

List all registered environments at a specific page
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --page [page]

</div>
</div>
</pre> 

List all registered environments with a specific page size
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --pagesize [pagesize]

</div>
</div>
</pre> 

List environments as JSON for use in scripts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --output-format json

</div>
</div>
</pre> 

List only the environments whose name contains a text
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --search [text]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -c, --count                  (optional) Display count only
  -h, --help                   help for list
      --orgId string           Organization ID
  -o, --output-format string   (optional) format to display in [table|json|yaml] (default "table")
      --page int               (optional) Page number of paginated results (default 1)
      --pagesize int           (optional) Number of results per page (default 10)
      --search string          (optional) list only the environments whose name contains this text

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
