---
title: mesheryctl-system-logs
display_title: false
command: system
subcommand: logs
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/logs/
---

# mesheryctl system logs

Print logs

## Synopsis

Print existing Meshery logs. Use --follow to continue streaming new log entries.

Pass a component name to print only that component's logs.
If a component name matches multiple Kubernetes pods, use the full pod name.

On Kubernetes, a container whose logs cannot be opened, such as one that is still waiting to start, does not hide the logs of the others.
With --follow on Kubernetes, healthy streams continue after another stream fails to open or read.
When active streams end, the command reports all read errors with their pod/container names.
Open errors are reported as they occur. If only opens failed, the command exits with a summary.
Press Ctrl-C to cancel log requests while they are opening or streaming. The command exits successfully after a clean end or request cancellation if no stream failed.
Kubernetes credential helpers run outside request cancellation. If a helper fails during an interrupt, the command reports the open error.

Use --tail to limit the number of existing lines and --since to print only recent logs.
The --tail limit applies to each container, not to the whole output.
The --since limit works in whole seconds, so it can also print lines up to a second older.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs [component...] [flags]

</div>
</div>
</pre> 

## Examples

Print existing Meshery logs
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs

</div>
</div>
</pre> 

Continue streaming new log entries (works with components also)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs --follow

</div>
</div>
</pre> 

Print existing logs for the named component, for example on a default Docker installation
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs meshery

</div>
</div>
</pre> 

Print the last 100 lines of each container
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs --tail 100

</div>
</div>
</pre> 

Print the logs of the last 10 minutes
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs --since 10m

</div>
</div>
</pre> 

Print the last 100 lines of each container from the last 10 minutes
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs --tail 100 --since 10m

</div>
</div>
</pre> 

Print the last 20 lines of the named component, then continue streaming new log entries
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system logs --tail 20 --follow meshery

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --follow           (Optional) Follow the stream of the Meshery's logs. Defaults to false.
  -h, --help             help for logs
      --since duration   (Optional) Print only logs newer than this duration, such as 30s, 10m or 1h. Defaults to no time limit.
      --tail int         (Optional) Number of most recent log lines to print per container. Use 0 for no existing lines and -1 for all lines. (default -1)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string    path to config file (default "~/.meshery/config.yaml")
  -c, --context string   (optional) temporarily change the current context.
  -v, --verbose          verbose output
  -y, --yes              (optional) assume yes for user interactive prompts.

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
