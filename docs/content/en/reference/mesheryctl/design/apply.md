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

apply a design and wait up to 2 minutes per resource for resources to become ready
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply -f [file | URL] --wait --wait-timeout 2m

</div>
</div>
</pre> 

preview applying a design using a server-side dry run
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design apply -f [file | URL] --dry-run

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --dry-run               Perform a server-side dry run without applying changes
  -f, --file string           Path to design file
  -h, --help                  help for apply
      --skip-save             Skip saving a design
      --skip-validation       Skip server-side validation of the design before deploying
      --wait                  Wait for design resources to reach the desired state
      --wait-timeout string   Maximum time to wait per resource when --wait is set (Go duration, e.g. 90s, 2m; max 30m)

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
