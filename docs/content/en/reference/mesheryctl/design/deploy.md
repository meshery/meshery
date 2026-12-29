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

Command will trigger deploy of design.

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
mesheryctl design deploy -f [filepath]

</div>
</div>
</pre> 

Deploy a saved design by name
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy [design-name]

</div>
</div>
</pre> 

Deploy a design and wait up to 2 minutes per resource for resources to become ready
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy -f [filepath] --wait --wait-timeout 2m

</div>
</div>
</pre> 

Preview a deployment using a server-side dry run
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy -f [filepath] --dry-run

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --dry-run               Perform a server-side dry run without applying changes
  -f, --file string           Path to design file
  -h, --help                  help for deploy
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

Usage of mesheryctl design deploy
![pattern-onboard-usage](../../../images/app-onboard.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
