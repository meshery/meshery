---
title: mesheryctl-model-build
display_title: false
command: model
subcommand: build
categories: [mesheryctl-model]
aliases:
- /reference/references/mesheryctl/model/build/
---

# mesheryctl model build

Create an OCI-compliant package from the model files

## Synopsis

Create an OCI-compliant package from the model files.
Model files are taken from [path]/[model-name]/[model-version] folder.
Expects input to be in the format scaffolded by the model init command.
When only [model-name] is provided, the model directory must contain exactly one version directory.
A version directory is a subdirectory holding model.json or model.yaml, directly or one level down.
Root-level files such as README.md, .gitignore, and LICENSE, and other subdirectories such as docs, do not affect this validation.
A path to a model directory, such as models/knative-serving, is refused as [model-name]/[model-version]; pass its parent directory with --path instead, as in: mesheryctl model build knative-serving --path models

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model build [flags]

</div>
</div>
</pre> 

## Examples

Create an OCI-compliant package from the model files
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model build [model-name]

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model build [model-name]/[model-version]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help          help for build
  -p, --path string   (optional) target directory to get model from (default: current dir) (default ".")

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
