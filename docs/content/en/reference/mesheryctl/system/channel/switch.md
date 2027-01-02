---
title: mesheryctl-system-channel-switch
display_title: false
command: system
subcommand: channel
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/channel/switch/
---

# mesheryctl system channel switch

Switch release channel and version

## Synopsis

Switch release channel and version of context in focus.
If you decline or do not answer the Kubernetes restart confirmation, the previous channel and version are restored.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system channel switch [stable|stable-version|edge|edge-version] [flags]

</div>
</div>
</pre> 

## Examples

Switch between release channels
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system channel switch [stable|stable-version|edge|edge-version]

</div>
</div>
</pre> 

If the restart confirmation is declined or unanswered, the previous channel is restored
If the restart fails, retry for the same context
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system start --context [context]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for switch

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
