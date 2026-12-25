---
title: mesheryctl-connection-transition
display_title: false
command: connection
subcommand: transition
categories: [mesheryctl-connection]
aliases:
- /reference/references/mesheryctl/connection/transition/
---

# mesheryctl connection transition

Show or change the status of a connection

## Synopsis

Show the statuses a connection can move to from its current status, or move it to one of them.
The allowed moves come from the connection definition of the connection's kind, the same ones the Connections page offers.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection transition [connection-name|connection-id] [status] [flags]

</div>
</div>
</pre> 

## Examples

Show the statuses a connection can move to
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection transition [connection-name|connection-id]

</div>
</div>
</pre> 

Connect a registered connection
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection transition [connection-name|connection-id] connected

</div>
</div>
</pre> 

Disconnect a connection
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection transition [connection-name|connection-id] disconnected

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for transition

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
