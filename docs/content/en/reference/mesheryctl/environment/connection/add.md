---
title: mesheryctl-environment-connection-add
display_title: false
command: environment
subcommand: connection
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/connection/add/
---

# mesheryctl environment connection add

Assign a connection to an environment

## Synopsis

Assign a connection to an environment. Assigning a connection the
environment already has is not an error.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection add [environmentId] [connectionId] [flags]

</div>
</div>
</pre> 

## Examples

Assign a connection to an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection add [environmentId] [connectionId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for add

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
