---
title: mesheryctl-event-watch
display_title: false
command: event
subcommand: watch
categories: [mesheryctl-event]
aliases:
- /reference/references/mesheryctl/event/watch/
---

# mesheryctl event watch

Stream events in real time

## Synopsis

Stream newly published Meshery events in real time over Server-Sent Events (SSE)

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch [flags]

</div>
</div>
</pre> 

## Examples

Stream all new events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch

</div>
</div>
</pre> 

Monitor errors and critical events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch --severity error,critical

</div>
</div>
</pre> 

Monitor connection-related events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch --category connection

</div>
</div>
</pre> 

Monitor deployment events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch --action deploy

</div>
</div>
</pre> 

Stream newline-delimited JSON for automation
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event watch --output-format json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --action strings         (optional) Only events for these actions, comma-separated (for example deploy)
      --category strings       (optional) Only events in these categories, comma-separated (for example connection)
  -h, --help                   help for watch
  -o, --output-format string   (optional) format to display in [table|json] (default "table")
      --severity strings       (optional) Only events with these severities, comma-separated [emergency|alert|critical|error|warning|informational|debug|success]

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