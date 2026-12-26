---
title: mesheryctl-adapter-remove
display_title: false
command: adapter
subcommand: remove
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/remove/
---

# mesheryctl adapter remove

Remove cloud and cloud native infrastructure

## Synopsis

Remove cloud and cloud native infrastructure from the Kubernetes clusters selected with --contexts.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter remove [flags]

</div>
</div>
</pre> 

## Examples

Remove Linkerd deployment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter remove linkerd --contexts [connection-id]

</div>
</div>
</pre> 

Remove Linkerd without an interactive prompt
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter remove linkerd --contexts [connection-id] --yes

</div>
</div>
</pre> 

Remove a Linkerd control plane found under a specific namespace (linkerd-ns)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter remove linkerd --contexts [connection-id] --namespace linkerd-ns

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --contexts string    Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -h, --help               help for remove
  -n, --namespace string   Kubernetes namespace where the mesh is deployed (default "default")
  -y, --yes                (optional) assume yes for user interactive prompts.

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token for authenticating to Meshery API
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
