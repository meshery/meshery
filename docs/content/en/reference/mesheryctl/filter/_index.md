---
title: mesheryctl-filter
display_title: false
command: filter
subcommand: nil
categories: [mesheryctl-filter]
aliases:
- /reference/references/mesheryctl/filter/
---

# mesheryctl filter

Manage WebAssembly filters

## Synopsis

View, list, delete, import, export and clone WebAssembly filters

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter [flags]

</div>
</div>
</pre> 

## Examples

Display total count of all available filters
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter --count

</div>
</div>
</pre> 

List filters (first 25 by default; use --page or --pagesize for more)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list

</div>
</div>
</pre> 

View a specific filter by name or ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter view [filter-name | ID]

</div>
</div>
</pre> 

Delete a filter by name or ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter delete [filter-name | ID]

</div>
</div>
</pre> 

Import a WASM filter from a local file or remote URI
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter import [filepath | URI]

</div>
</div>
</pre> 

Export a filter's WASM file by name or ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter export [filter-name | ID]

</div>
</div>
</pre> 

Clone a filter by name or ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter clone [filter-name | ID] --name [new-name]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --count          (optional) Get the number of filters in total
  -h, --help           help for filter
  -t, --token string   Path to token file default from current context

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
