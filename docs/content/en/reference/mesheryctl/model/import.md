---
title: mesheryctl-model-import
display_title: false
command: model
subcommand: import
categories: [mesheryctl-model]
aliases:
- /reference/references/mesheryctl/model/import/
---

# mesheryctl model import

Import models

## Synopsis

Import models by specifying the directory, file, or URL. You can also provide a template JSON file and registrant name

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import [flags]

</div>
</div>
</pre> 

## Examples

Import model
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [URI]

</div>
</div>
</pre> 

Import model from a URL to a meshery model
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [URL]

</div>
</div>
</pre> 

Import model from an OCI artifact
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [OCI]

</div>
</div>
</pre> 

Import model from a tar.gz file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [path-to-model.tar.gz]

</div>
</div>
</pre> 

Import model from a path
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [path-to-model]

</div>
</div>
</pre> 

Import model using CSV files
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl model import --file [path-to-csv-directory]

</div>
</div>
</pre> 

### JSON registration summary

```sh
mesheryctl model import --file ./model.tar.gz --output-format json
```

Use JSON output to read the result of this registration from stdout. The summary includes the model's `name` and release `version`, `componentCount`, `components`, `totalErrCount`, `failures`, and `help`. If the import registers multiple models, their names and releases appear in `models`. Each successful component row includes `name`, `kind`, and its resource API `version`. The component's `version` is empty when the server does not report it.

If the server reports any registration failures, the command writes the summary and then exits nonzero, including when part of the import succeeds. The default table output continues to return success for partial imports that registered a model. Use the same flag with a directory, a file, an archive, a URL, or an OCI artifact archive.

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string            Specify path to the file or directory
  -h, --help                   help for import
  -o, --output-format string   Print the registration summary as json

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
