---
title: mesheryctl-model-generate
display_title: false
command: model
subcommand: generate
categories: [mesheryctl-model]
aliases:
- /reference/references/mesheryctl/model/generate/
---

# mesheryctl model generate

Generate models from a file

## Synopsis

Generate models by specifying the directory, file, or URL. You can also provide a template JSON file and registrant name.

For CSV input, omit --model to generate all publishable models. To generate one model,
pass its name with --model or -m. Empty or whitespace-only names are rejected.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model generate [flags]

</div>
</div>
</pre> 

## Examples

Generate a model from a CSV directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model generate -f [path-to-csv-directory]

</div>
</div>
</pre> 

Generate a model from a URL based on a JSON template
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model generate -f [URL] -t [path-to-template.json]

</div>
</div>
</pre> 

Generate a model from a URL based on a JSON template skipping registration
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model generate --file [URL] --template [path-to-template.json] --skip-registration

</div>
</div>
</pre> 

Generate a specific model from a CSV directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model generate -f [path-to-csv-directory] -m [model-name]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string         Specify path to the file or directory
  -h, --help                help for generate
  -m, --model string        Generate only the specified model from CSV input
      --skip-registration   Skip registration of the model (default is false)
  -t, --template string     Specify path to the template JSON file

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
