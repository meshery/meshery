---
title: mesheryctl-design-export
display_title: false
command: design
subcommand: export
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/export/
---

# mesheryctl design export

Export a design from Meshery

## Synopsis

The 'export' command allows you to export a specific design from your Meshery server.
You can specify the design by its name or ID and optionally define the type of design.
A design name or ID is required; an empty or blank name is rejected.
The command also supports specifying an output directory where the exported design will be saved.
By default, the exported design will be saved in the current directory. The different types of design
type allowed are oci, original, and current. The default design type is current.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design export [design-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Export a design with a specific ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design export [design-name | ID]

</div>
</div>
</pre> 

Export a design with a specific ID and type
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design export [design-name | ID] --type [design-type]

</div>
</div>
</pre> 

Export a design and save it to a specific directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design export [design-name | ID] --output ./designs

</div>
</div>
</pre> 

Export a design with a specific type and save it to a directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design export [design-name | ID] --type [design-type] --output ./exports

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help            help for export
  -o, --output string   Specify the output directory to save the design
      --type string     Type of export: current (Meshery design YAML), original (the source the design was imported from, or the Meshery design YAML for a design created in Meshery) or oci (OCI image tarball)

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
