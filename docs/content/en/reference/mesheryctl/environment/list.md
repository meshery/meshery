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

List detailed information of all registered environments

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

List one page of environments as JSON or YAML for scripting. The structured output contains the environment page returned by the API, including pagination and total-count fields. Use `--page` and `--pagesize` to select a page; unlike table output, structured output does not prompt for additional pages. After `--output-format` is validated, `--count` takes precedence over JSON or YAML output.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId] --output-format json
mesheryctl environment list --orgId [orgId] -o yaml --page [page] --pagesize [pagesize]

</div>
</div>
</pre>

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -c, --count          (optional) Display count only
  -h, --help           help for list
      --orgId string   Organization ID
  -o, --output-format string   (optional) format to display in [table|json|yaml] (default "table")
      --page int       (optional) Page number of paginated results (default 1)
      --pagesize int   (optional) Number of results per page (default 10)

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
