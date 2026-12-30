---
title: mesheryctl-filter-clone
display_title: false
command: filter
subcommand: clone
categories: [mesheryctl-filter]
aliases:
- /reference/references/mesheryctl/filter/clone/
---

# mesheryctl filter clone

Clone a WebAssembly filter

## Synopsis

Make a private copy of a filter stored in Meshery.
The filter can be given by name or ID, or by a unique prefix of either, as with
'mesheryctl filter delete'. The copy is named after --name, or
"[filter-name] (Copy)" by default, as in the UI.
Surrounding whitespace is trimmed from the name or ID; blank or whitespace-only values are rejected.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter clone [filter-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Clone a filter by name; the copy is named "[filter-name] (Copy)"
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter clone [filter-name]

</div>
</div>
</pre> 

Clone a filter by ID and choose the name of the copy
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter clone [filter-id] --name [new-name]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help          help for clone
  -n, --name string   (optional) name of the copy (default: "[filter-name] (Copy)")

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
