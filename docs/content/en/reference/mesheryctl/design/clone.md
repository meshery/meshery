---
title: mesheryctl-design-clone
display_title: false
command: design
subcommand: clone
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/clone/
---

# mesheryctl design clone

Clone a design

## Synopsis

Make a private copy of a saved design.
The design can be given by name or ID, or by a unique prefix of either. The
copy is named after --name, or "[design-name] (Copy)" by default, as in the UI.
Surrounding whitespace is trimmed from the name or ID; blank or whitespace-only values are rejected.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design clone [design-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Clone a design by name; the copy is named "[design-name] (Copy)"
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design clone [design-name]

</div>
</div>
</pre> 

Clone a design by ID and choose the name of the copy
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design clone [design-id] --name [new-name]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help          help for clone
  -n, --name string   (optional) name of the copy (default: "[design-name] (Copy)")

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
