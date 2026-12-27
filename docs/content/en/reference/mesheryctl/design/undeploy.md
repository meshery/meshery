---
title: mesheryctl-design-undeploy
display_title: false
command: design
subcommand: undeploy
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/undeploy/
---

# mesheryctl design undeploy

Undeploy design

## Synopsis

Undeploy design will trigger undeploy of design by ID or from a file or URL.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy [design-id] [flags]

</div>
</div>
</pre> 

## Examples

Undeploy design by providing its ID (or unique ID prefix)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy [design-id]

</div>
</div>
</pre> 

Undeploy design by providing file path or URL
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string   Path to design file or URL
  -h, --help          help for undeploy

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
