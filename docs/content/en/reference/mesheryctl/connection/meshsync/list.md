---
title: mesheryctl-connection-meshsync-list
display_title: false
command: connection
subcommand: meshsync
categories: [mesheryctl-connection]
aliases:
- /reference/references/mesheryctl/connection/meshsync/list/
---

# mesheryctl connection meshsync list

List the Kubernetes resources discovered by MeshSync

## Synopsis

List the Kubernetes resources that MeshSync has discovered in your connected clusters.
Narrow the list with --kind, --namespace and --model, each of which can be given more
than once, and with --search, which matches resource names.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection meshsync list [flags]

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

List the pods and services of the default namespace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection meshsync list --kind Pod --kind Service --namespace default

</div>
</div>
</pre> 

Display only the number of discovered resources
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection meshsync list --count

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -c, --count               Display the number of discovered resources only
  -h, --help                help for list
  -k, --kind strings        Show only resources of this kind (repeatable)
  -m, --model strings       Show only resources of this model (repeatable)
  -n, --namespace strings   Show only resources in this namespace, and the namespace itself (repeatable)
  -p, --page int            Page number (default 1)
      --pagesize int        Number of resources per page (default 10)
  -s, --search string       Show only resources whose name matches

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
