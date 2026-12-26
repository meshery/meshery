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

Undeploy design will trigger undeploy of design by ID or from a file or URL, from the Kubernetes clusters selected with --contexts.
	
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
mesheryctl design undeploy [design-id] --contexts [connection-id]

</div>
</div>
</pre> 

Undeploy design by providing file path or URL
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL] --contexts [connection-id]

</div>
</div>
</pre> 

Undeploy design from every cluster connected to Meshery Server without a prompt
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL] --contexts all --yes

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --contexts string   Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -f, --file string       Path to design file or URL
  -h, --help              help for undeploy
  -y, --yes               (optional) assume yes for user interactive prompts.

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
