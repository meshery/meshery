---
title: mesheryctl-environment-connection-remove
display_title: false
command: environment
subcommand: connection
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/connection/remove/
---

# mesheryctl environment connection remove

Remove a connection from an environment

## Synopsis

Remove a connection from an environment. The connection itself is not deleted.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection remove [environmentId] [connectionId] [flags]

</div>
</div>
</pre> 

## Examples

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
  -h, --help   help for remove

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
