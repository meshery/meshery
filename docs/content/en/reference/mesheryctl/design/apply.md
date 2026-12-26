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

Apply design will trigger deploy of the design file to the Kubernetes clusters selected with --contexts.
	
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
mesheryctl design apply -f [file | URL] --contexts [connection-id]

</div>
</div>
</pre> 

deploy a saved design
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply [design-name] --contexts [connection-id]

</div>
</div>
</pre> 

apply a design file to every cluster connected to Meshery Server
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply -f [file | URL] --contexts all

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --contexts string   Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -f, --file string       Path to design file
  -h, --help              help for apply
      --skip-save         Skip saving a design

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
