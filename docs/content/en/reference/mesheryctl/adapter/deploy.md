---
title: mesheryctl-adapter-deploy
display_title: false
command: adapter
subcommand: deploy
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/deploy/
---

# mesheryctl adapter deploy

Deploy infrastructure to the selected Kubernetes clusters

## Synopsis

Deploy infrastructure to the Kubernetes clusters selected with --contexts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy [flags]

</div>
</div>
</pre> 

## Examples

Deploy infrastructure interactively in the default namespace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy --contexts [connection-id]

</div>
</div>
</pre> 

Deploy infrastructure
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy linkerd --contexts [connection-id]

</div>
</div>
</pre> 

Deploy Linkerd mesh on a specific namespace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy linkerd --namespace linkerd-ns --contexts [connection-id]

</div>
</div>
</pre> 

Deploy Linkerd mesh on every cluster connected to Meshery Server and wait for it to be deployed
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter deploy linkerd --contexts all --watch

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --contexts string    Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -h, --help               help for deploy
  -n, --namespace string   Kubernetes namespace to be used for deploying the validation tests and sample workload (default "default")
  -t, --token string       Path to token for authenticating to Meshery API
  -w, --watch              Watch for events and verify operation (in beta testing)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## Screenshots

Usage of mesheryctl adapter deploy
![mesh-deploy-usage](../../../images/deploy-mesh.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
