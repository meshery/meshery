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

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --follow   (Optional) Follow the stream of the Meshery's logs. Defaults to false.
  -h, --help     help for logs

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
