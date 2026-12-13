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
mesheryctl design deploy -f [filepath] -s [source type]

</div>
</div>
</pre> 

Deploy a saved design by name:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design deploy [design-name]

</div>
</div>
</pre>

For saved-design name matching, see [the design command reference]({{< ref "reference/mesheryctl/design/_index.md" >}}#applying-or-deploying-a-saved-design-by-name).

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string          Path to design file
  -h, --help                 help for deploy
      --skip-save            Skip saving a design
  -s, --source-type string   Type of source file (ex. manifest / compose / helm)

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
