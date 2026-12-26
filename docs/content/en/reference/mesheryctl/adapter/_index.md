---
title: mesheryctl-adapter
display_title: false
command: adapter
subcommand: nil
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/
---

# mesheryctl adapter

Connect and use Meshery adapters

## Synopsis

Provisioning, configuration, and on-going operational management of cloud and cloud native infrastructure.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter [flags]

</div>
</div>
</pre> 

## Examples

Deploy infrastructure using an adapter
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy [mesh-name] --contexts [connection-id]

</div>
</div>
</pre> 

Validate conformance to predefined standards
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter validate [mesh-name] --adapter [adapter-name] --spec smi --contexts [connection-id]

</div>
</div>
</pre> 

Remove deployed infrastructure
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter remove [mesh-name] --contexts [connection-id]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for adapter
  -t, --token string   Path to token for authenticating to Meshery API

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
