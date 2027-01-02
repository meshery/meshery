---
title: mesheryctl-environment-connection
display_title: false
command: environment
subcommand: connection
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/connection/
---

# mesheryctl environment connection

List, add and remove the connections of an environment

## Synopsis

List the connections assigned to an environment, assign a connection to it, or remove one from it.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection [flags]

</div>
</div>
</pre> 

## Examples

List the connections of an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection list [environmentId]

</div>
</div>
</pre> 

Assign a connection to an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection add [environmentId] [connectionId]

</div>
</div>
</pre> 

Remove a connection from an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection remove [environmentId] [connectionId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for connection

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
