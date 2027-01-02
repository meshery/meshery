---
title: mesheryctl-model-export
display_title: false
command: model
subcommand: export
categories: [mesheryctl-model]
aliases:
- /reference/references/mesheryctl/model/export/
---

# mesheryctl model export

Export registered models

## Synopsis

Export the registered model to the specified output type
Provide either a model name or --model-id, not both.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export [model-name] [flags]

</div>
</div>
</pre> 

## Examples

Export a model by name (default output type is oci)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export [model-name] -o [oci|tar]

</div>
</div>
</pre> 

Export a model by ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export --model-id [model-id]

</div>
</div>
</pre> 

Export a model by name in JSON type (default is YAML)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export [model-name] -t [yaml|json]

</div>
</div>
</pre> 

Export a model by name in YAML type in a specific location
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export [model-name] -l [path-to-location]

</div>
</div>
</pre> 

Export a model by name in YAML type discarding components and relationships
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export [model-name] --discard-components --discard-relationships

</div>
</div>
</pre> 

Export a model version by name in YAML type
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model export meshery-core --version 0.7.2

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -c, --discard-components       (optional) whether to discard components in the exported model definition (default = false)
  -r, --discard-relationships    (optional) whether to discard relationships in the exported model definition (default = false)
  -h, --help                     help for export
      --model-id string          (optional) ID of the model to export; mutually exclusive with [model-name]
  -t, --output-format string     (optional) format to display in [json|yaml] (default = yaml) (default "yaml")
  -l, --output-location string   (optional) output location (default = current directory) (default "./")
  -o, --output-type string       (optional) format to display in [oci|tar] (default = oci) (default "oci")
      --version string           (optional) exact registered model version (e.g. 0.7.2 or v0.7.2)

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
