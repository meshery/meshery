---
title: mesheryctl-connection-view
display_title: false
command: connection
subcommand: view
categories: [mesheryctl-connection]
aliases:
- /reference/references/mesheryctl/connection/view/
---

# mesheryctl connection view

View a connection

## Synopsis

View a connection by its ID or name.
The connection name or ID must contain at least one non-whitespace character.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection view [flags]

</div>
</div>
</pre> 

## Examples

View details of a specific connection in default format (yaml)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection view [connection-name|connection-id]

</div>
</div>
</pre> 

View details of a specific connection in JSON format
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection view [connection-name|connection-id] --output-format json

</div>
</div>
</pre> 

View details of a specific connection in json format and save it to a file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl connection view [connection-name|connection-id] --output-format json --save

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for view
  -o, --output-format string   (optional) format to display in [json|yaml] (default "yaml")
  -s, --save                   (optional) save output as a JSON/YAML file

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
