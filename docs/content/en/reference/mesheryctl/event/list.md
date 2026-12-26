---
title: mesheryctl-event-list
display_title: false
command: event
subcommand: list
categories: [mesheryctl-event]
aliases:
- /reference/references/mesheryctl/event/list/
---

# mesheryctl event list

List events

## Synopsis

List the events recorded by Meshery, newest first

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list [flags]

</div>
</div>
</pre> 

## Examples

List events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list

</div>
</div>
</pre> 

List only failures
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --severity error,critical

</div>
</div>
</pre> 

List the unread events about connections
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --category connection --status unread

</div>
</div>
</pre> 

List events that match a text
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --search [text]

</div>
</div>
</pre> 

List a specific page of events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --page 2 --pagesize 25

</div>
</div>
</pre> 

Display the number of matching events
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --severity error --count

</div>
</div>
</pre> 

List events as JSON for use in scripts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl event list --output-format json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --action strings         (optional) Only events for these actions, comma-separated (for example deploy)
      --category strings       (optional) Only events in these categories, comma-separated (for example connection)
  -c, --count                  (optional) Display count only
  -h, --help                   help for list
  -o, --output-format string   (optional) format to display in [table|json|yaml] (default "table")
  -p, --page int               (optional) Page number of paginated results (default 1)
      --pagesize int           (optional) Number of events per page (max 100) (default 10)
      --search string          (optional) Only events that match this text
      --severity strings       (optional) Only events with these severities, comma-separated [emergency|alert|critical|error|warning|informational|debug|success]
      --status string          (optional) Only events with this status [read|unread]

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
