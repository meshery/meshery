---
title: mesheryctl-connection-list
display_title: false
command: connection
subcommand: list
categories: [mesheryctl-connection]
aliases:
- /reference/references/mesheryctl/connection/list/
---

# mesheryctl connection list

List all the connections

## Synopsis

List all available connections.
JSON and YAML output contain one page of results.
--count takes precedence over the selected format.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list [flags]

</div>
</div>
</pre> 

## Examples

List all the connections
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list

</div>
</div>
</pre> 

List all the connections with page number
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --page [page-number]

</div>
</div>
</pre> 

List all the connections matching a specific kind and status
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --kind [kind] --status [status]

</div>
</div>
</pre> 

List all the connections matching a set of kinds and statuses
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --kind [kind] --kind [kind] --status [status] --status [status]

</div>
</div>
</pre> 

List only the connections whose name contains a text
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --search [text]

</div>
</div>
</pre> 

List all the connections matching a set of kinds using comma-separated values (whitespace is trimmed)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --kind "kubernetes, prometheus"

</div>
</div>
</pre> 

Display total count of all available connections
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --count

</div>
</div>
</pre> 

List connections as JSON for use in scripts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --output-format json

</div>
</div>
</pre> 

Print a specific page of connections as YAML
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection list --output-format yaml --page 2 --pagesize 5

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -c, --count                  Display the count of total available connections
  -h, --help                   help for list
  -k, --kind strings           Filter connections by kind (comma-separated values; whitespace is trimmed)
  -o, --output-format string   Display format [table|json|yaml] (default "table")
  -p, --page int               Page number (default 1)
      --pagesize int           Number of connections per page (max 100) (default 10)
      --search string          List only the connections whose name contains this text
  -s, --status strings         Filter connections by status (comma-separated values; whitespace is trimmed)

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
