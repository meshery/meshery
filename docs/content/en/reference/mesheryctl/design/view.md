---
title: mesheryctl-design-view
display_title: false
command: design
subcommand: view
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/view/
---

# mesheryctl design view

Display design content

## Synopsis

Display the content of a specific design based on name or id.
	For a single design, component and relationship counts go to stderr when available.
	Redirect stdout to save the original JSON or YAML output.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design view [design-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

view a design
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design view [design-name | ID]

</div>
</div>
</pre> 

fetch a design directly by UUID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design view --id 3817ec9a-1d83-4f6f-9154-0fd4408ba9f0

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -a, --all                    (optional) view all designs available
  -h, --help                   help for view
      --id string              Fetch a design directly by its full UUID without listing designs
  -o, --output-format string   (optional) format to display in [json|yaml] (default "yaml")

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

## Screenshots

Usage of mesheryctl design view
![pattern-view-usage](../../../images/patternView.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
