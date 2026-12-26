---
title: mesheryctl-filter-export
display_title: false
command: filter
subcommand: export
categories: [mesheryctl-filter]
aliases:
- /reference/references/mesheryctl/filter/export/
---

# mesheryctl filter export

Export a WebAssembly filter

## Synopsis

Download the WebAssembly (WASM) binary of a filter stored in Meshery.
The filter can be given by name or ID, or by a unique prefix of either, as with
'mesheryctl filter delete'. The file is written to [filter-name].wasm in the
current directory unless --output-file is set; the directory of
--output-file must already exist. An existing file is not overwritten
unless --force is given.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter export [filter-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Export a filter by name to [filter-name].wasm in the current directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter export [filter-name]

</div>
</div>
</pre> 

Export a filter by ID to a chosen path
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter export [filter-id] --output-file my-filter.wasm

</div>
</div>
</pre> 

Replace a file that already exists
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter export [filter-name] -o my-filter.wasm --force

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --force                (optional) overwrite the output file if it already exists
  -h, --help                 help for export
  -o, --output-file string   (optional) path of the file to write (default: [filter-name].wasm in the current directory)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
