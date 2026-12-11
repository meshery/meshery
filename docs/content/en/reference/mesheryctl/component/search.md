---
title: mesheryctl-component-search
display_title: false
command: component
subcommand: search
categories: [mesheryctl-component]
aliases:
- /reference/references/mesheryctl/component/search/
---

# mesheryctl component search

Search registered components

## Synopsis

Search components registered in Meshery Server based on kind. The query text is required and cannot contain only whitespace. Leading and trailing whitespace is automatically trimmed.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl component search [flags]

</div>
</div>
</pre> 

## Examples

Search for components using a query
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl component search [query-text]

</div>
</div>
</pre> 

Search for multi-word component names (must be quoted)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl component search "Component name"

</div>
</div>
</pre> 

Search list of components of specified page [int]
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl component search [query-text] [--page 1]

</div>
</div>
</pre> 

## Notes

- Query text is required and cannot consist of only whitespace
- Leading and trailing whitespace in the query is automatically trimmed

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for search
  -p, --page int       (optional) List next set of components with --page (default = 1) (default 1)
  -s, --pagesize int   (optional) List next set of components with --pagesize (default = 10) (default 10)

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
