---
title: mesheryctl-adapter-validate
display_title: false
command: adapter
subcommand: validate
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/validate/
---

# mesheryctl adapter validate

Validate conformance to predefined standards

## Synopsis

Validate predefined conformance to different standard specifications on the Kubernetes clusters selected with --contexts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter validate [flags]

</div>
</div>
</pre> 

## Examples

Validate conformance to predefined standards
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter validate [mesh name] --adapter [name of the adapter] --token [path to token for authentication] --spec [specification to be used for conformance test] --contexts [connection-id]

</div>
</div>
</pre> 

Validate Istio to predefined standards
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl adapter validate istio --adapter meshery-istio --spec smi --contexts [connection-id]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -a, --adapter string    (Required) Adapter to use for validation (default "meshery-nsm")
      --contexts string   Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes') or Kubernetes context IDs, or 'all' for every cluster connected to this Meshery Server
  -h, --help              help for validate
  -s, --spec string       (Required) specification to be used for conformance test (smi/istio-vet) (default "smi")
  -t, --token string      Path to token for authenticating to Meshery API
  -w, --watch             Watch for events and verify operation (in beta testing)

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

Usage of mesheryctl adapter validate
![mesh-validate-usage](../../../images/mesh-validate.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
