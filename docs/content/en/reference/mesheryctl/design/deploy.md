---
title: mesheryctl-design-deploy
display_title: false
command: design
subcommand: deploy
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/deploy/
---

# mesheryctl design deploy

Deploy design

## Synopsis

Command will trigger deploy of design to the Kubernetes clusters selected with --contexts.

The --source-type (-s) flag is deprecated and accepted only for backward compatibility:
its value is ignored and the source type is detected automatically. It will be removed in
a future release.


<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy [flags]

</div>
</div>
</pre> 

## Examples

Deploy design by providing file path
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy -f [filepath] --contexts [connection-id]

</div>
</div>
</pre> 

Deploy a saved design by name
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy [design-name] --contexts [connection-id]

</div>
</div>
</pre> 

Deploy design to every cluster connected to Meshery Server
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy -f [filepath] --contexts all

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --contexts string   Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -f, --file string       Path to design file
  -h, --help              help for deploy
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

Usage of mesheryctl design deploy
![pattern-onboard-usage](../../../images/app-onboard.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
