---
title: mesheryctl-dev
display_title: false
command: dev
subcommand: nil
categories: [mesheryctl-dev]
aliases:
- /reference/references/mesheryctl/dev/
---

# mesheryctl dev

Developer workflow commands for contributing to Meshery

## Synopsis

Dev groups commands that help contributors work on the Meshery codebase
itself, such as reproducing the required CI checks locally before pushing.
Find more information at: https://docs.meshery.io/reference/mesheryctl/dev

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev [flags]

</div>
</div>
</pre> 

## Examples

Run the required Go checks locally before pushing:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for dev

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
