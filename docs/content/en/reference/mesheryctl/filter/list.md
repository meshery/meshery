---
title: mesheryctl-filter-list
display_title: false
command: filter
subcommand: list
categories: [mesheryctl-filter]
aliases:
- /reference/references/mesheryctl/filter/list/
---

# mesheryctl filter list

List filters

## Synopsis

Display list of all available filter files.
	With --catalog, list the filters published to the catalog instead.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list [filter-name] [flags]

</div>
</div>
</pre> 

## Examples

List all WASM filter files present (maximum 25 filters)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list

</div>
</div>
</pre> 

Search for filter
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list Test

</div>
</div>
</pre> 

Search for filter with space
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list 'Test Filter'

</div>
</div>
</pre> 

List the filters published to the catalog
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter list --catalog

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --catalog        (optional) List the filters published to the catalog instead of your own
  -c, --count          (optional) Display count only
  -h, --help           help for list
  -p, --page int       (optional) List next set of filters with --page (default = 1) (default 1)
  -s, --pagesize int   (optional) List next set of filters with --pagesize (default = 25) (default 25)
  -v, --verbose        Display full length user and filter file identifiers

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
