---
title: mesheryctl-design-apply
display_title: false
command: design
subcommand: apply
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/apply/
---

# mesheryctl design apply

Apply design file

## Synopsis

Apply design will trigger deploy of the design file.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply [flags]

</div>
</div>
</pre> 

## Examples

apply a design file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply -f [file | URL]

</div>
</div>
</pre> 

deploy a saved design
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply [design-name]

</div>
</div>
</pre> 

For saved-design name matching, see [the design command reference]({{< ref "reference/mesheryctl/design/_index.md" >}}#applying-or-deploying-a-saved-design-by-name).

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string   Path to design file
  -h, --help          help for apply
      --skip-save     Skip saving a design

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

Usage of mesheryctl design apply
![pattern-apply-usage](../../../images/patternApply.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
