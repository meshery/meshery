---
title: mesheryctl-connection-meshsync
display_title: false
command: connection
subcommand: meshsync
categories: [mesheryctl-connection]
aliases:
- /reference/references/mesheryctl/connection/meshsync/
---

# mesheryctl connection meshsync

View the Kubernetes resources discovered by MeshSync

## Synopsis

View the Kubernetes resources that MeshSync has discovered in your connected clusters.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection meshsync [flags]

</div>
</div>
</pre> 

## Examples

List the resources discovered by MeshSync
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection meshsync list

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for meshsync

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
